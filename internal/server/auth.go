package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pedrOfsilveira/sc25kgo/internal/store"
)

// Login sessions use an HttpOnly cookie holding a random token. Requests to
// /api/* (except /api/auth/*) need a valid session; the handler finds the
// runner in the request context.

const sessionCookie = "sc25k_session"

type ctxKey struct{}

// currentUser returns the runner attached by requireUser.
func currentUser(r *http.Request) store.Profile {
	p, _ := r.Context().Value(ctxKey{}).(store.Profile)
	return p
}

// requireUser rejects requests without a valid session with 401.
func (s *Server) requireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			respondError(w, http.StatusUnauthorized, "login required")
			return
		}
		user, err := s.store.SessionUser(r.Context(), c.Value)
		if errors.Is(err, store.ErrNotFound) {
			clearSessionCookie(w, r)
			respondError(w, http.StatusUnauthorized, "login required")
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, user)))
	}
}

// requireAdmin is requireUser plus an admin check.
func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request) {
		if !currentUser(r).IsAdmin {
			respondError(w, http.StatusForbidden, "admins only")
			return
		}
		next(w, r)
	})
}

// isHTTPS reports whether the client reached us over TLS, directly or through
// a reverse proxy (Caddy, Fly.io) that sets X-Forwarded-Proto.
func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int(store.SessionTTL / time.Second),
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode,
	})
}

// sameOrigin blocks cross-site state-changing requests (CSRF). SameSite=Lax
// cookies already stop most of them; this also covers older browsers. Requests
// without an Origin header (curl, same-origin GETs) pass.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || !strings.EqualFold(u.Host, r.Host) {
					respondError(w, http.StatusForbidden, "cross-origin request blocked")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// --- Login rate limiting ------------------------------------------------------

// loginLimiter allows a few login attempts per client IP, then makes the
// client wait. In memory only: a restart resets it.
type loginLimiter struct {
	mu       sync.Mutex
	attempts map[string][]time.Time
}

const (
	maxLoginFailures = 10
	loginWindow      = 15 * time.Minute
)

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{attempts: map[string][]time.Time{}}
}

// clientIP identifies the caller for rate limiting. Proxy headers can be
// forged by anyone who reaches us directly, so one is used only when the
// operator names it (SC25K_CLIENT_IP_HEADER). The last address is the one
// appended by the nearest proxy; earlier ones come from the client.
func (s *Server) clientIP(r *http.Request) string {
	if h := s.opts.ClientIPHeader; h != "" {
		if v := r.Header.Values(h); len(v) > 0 {
			parts := strings.Split(v[len(v)-1], ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// take reserves an attempt before the password is checked (so parallel
// guesses count too) and returns how long to wait, or 0 if it may proceed.
func (l *loginLimiter) take(ip string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := time.Now().Add(-loginWindow)
	for k, times := range l.attempts { // drop expired entries
		for len(times) > 0 && !times[0].After(cutoff) {
			times = times[1:]
		}
		if len(times) == 0 {
			delete(l.attempts, k)
		} else {
			l.attempts[k] = times
		}
	}
	if times := l.attempts[ip]; len(times) >= maxLoginFailures {
		return time.Until(times[0].Add(loginWindow))
	}
	l.attempts[ip] = append(l.attempts[ip], time.Now())
	return 0
}

func (l *loginLimiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, ip)
}

// --- Handlers -----------------------------------------------------------------

type credentials struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

// handleAuthState tells the UI what to show: setup, login or the app.
func (s *Server) handleAuthState(w http.ResponseWriter, r *http.Request) {
	needsSetup, err := s.store.NeedsSetup(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var user *store.Profile
	if c, err := r.Cookie(sessionCookie); err == nil {
		if p, err := s.store.SessionUser(r.Context(), c.Value); err == nil {
			user = &p
		}
	}
	respondJSON(w, http.StatusOK, map[string]any{"needsSetup": needsSetup, "user": user})
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, p store.Profile, status int) {
	token, err := s.store.CreateSession(r.Context(), p.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	setSessionCookie(w, r, token)
	respondJSON(w, status, p)
}

// handleSetup names the first admin and sets their password (first run only).
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if wait := s.limiter.take(ip); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		respondError(w, http.StatusTooManyRequests, "too many attempts, try again later")
		return
	}
	var in struct {
		Name      string `json:"name"`
		Password  string `json:"password"`
		SetupCode string `json:"setupCode"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if !s.checkSetupCode(in.SetupCode) {
		s.log.Warn("setup with a wrong code", "ip", ip)
		respondError(w, http.StatusForbidden, "wrong setup code: it is printed in the server log")
		return
	}
	p, err := s.store.Setup(r.Context(), in.Name, in.Password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.log.Info("setup complete", "user", p.Name)
	s.startSession(w, r, p, http.StatusCreated)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if wait := s.limiter.take(ip); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		respondError(w, http.StatusTooManyRequests, "too many failed logins, try again later")
		return
	}
	var in credentials
	if !decodeJSON(w, r, &in) {
		return
	}
	p, err := s.store.Authenticate(r.Context(), in.Name, in.Password)
	if errors.Is(err, store.ErrBadCredentials) {
		s.log.Warn("failed login", "ip", ip)
		respondError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.limiter.reset(ip)
	s.startSession(w, r, p, http.StatusOK)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.store.DeleteSession(r.Context(), c.Value); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	c, _ := r.Cookie(sessionCookie) // present: requireUser checked it
	if err := s.store.ChangePassword(r.Context(), currentUser(r).ID, in.Current, in.New, c.Value); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- Admin: manage players ----------------------------------------------------

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	respondJSON(w, http.StatusOK, users)
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name     string `json:"name"`
		Password string `json:"password"`
		IsAdmin  bool   `json:"isAdmin"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	p, err := s.store.CreateUser(r.Context(), in.Name, in.Password, in.IsAdmin)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.log.Info("user created", "by", currentUser(r).Name, "user", p.Name)
	respondJSON(w, http.StatusCreated, p)
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		respondError(w, http.StatusBadRequest, "invalid user id")
		return
	}
	if id == currentUser(r).ID {
		respondError(w, http.StatusBadRequest, "you can't delete yourself")
		return
	}
	photos, err := s.store.DeleteUser(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.removePhotos(photos)
	s.log.Info("user deleted", "by", currentUser(r).Name, "id", id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		respondError(w, http.StatusBadRequest, "invalid user id")
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := s.store.SetPassword(r.Context(), id, in.Password); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRanking(w http.ResponseWriter, r *http.Request) {
	ranking, err := s.store.Ranking(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	respondJSON(w, http.StatusOK, ranking)
}

// --- First-run setup code -------------------------------------------------------

// announceSetup makes sure there is a setup code and, while nobody has a
// password yet, prints it to the log. Only someone who can read the server
// log (the owner) can create the first admin, so a freshly deployed instance
// is not claimed by whoever happens to open the URL first.
func (s *Server) announceSetup() {
	ctx := context.Background()
	need, err := s.store.NeedsSetup(ctx)
	if err != nil {
		s.log.Error("check setup", "err", err)
		return
	}
	if !need {
		return
	}
	if s.opts.SetupCode == "" {
		// Kept in the database, so a restart before setup doesn't change it.
		if s.opts.SetupCode, err = s.store.SetupCode(ctx, newSetupCode); err != nil {
			s.log.Error("setup code", "err", err)
			s.opts.SetupCode = newSetupCode() // still usable until the next restart
		}
	}
	s.log.Warn("first run: open the app and enter this setup code to create the admin player",
		"setup_code", s.opts.SetupCode)
}

// newSetupCode returns a short random code such as "K7QM-2XDP" (no 0/O/1/I).
func newSetupCode() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // 32 symbols: no modulo bias
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	out := make([]byte, 0, 9)
	for i, c := range b {
		if i == 4 {
			out = append(out, '-')
		}
		out = append(out, alphabet[int(c)%len(alphabet)])
	}
	return string(out)
}

// checkSetupCode compares ignoring case, spaces and dashes. With no code (the
// instance was already set up) nothing matches.
func (s *Server) checkSetupCode(got string) bool {
	if s.opts.SetupCode == "" {
		return false
	}
	norm := func(v string) []byte {
		return []byte(strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(v)))
	}
	return subtle.ConstantTimeCompare(norm(got), norm(s.opts.SetupCode)) == 1
}
