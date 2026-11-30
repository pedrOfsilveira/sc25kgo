// Package server is the HTTP layer: JSON API handlers, middleware and the
// embedded web UI. It depends only on the store package and net/http.
package server

import (
	"crypto/subtle"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/pedrOfsilveira/sc25kgo/internal/store"
)

// Options configures the HTTP handler.
type Options struct {
	// Password, when non-empty, protects everything except /healthz with
	// HTTP Basic Auth (any username). Use it whenever the app is reachable
	// from the internet.
	Password string
	// Static is the file system with the web UI (index.html at its root).
	Static fs.FS
	// PhotoDir is where run photos are stored. Created on first upload.
	PhotoDir string
	// Logger receives one line per request. Defaults to slog.Default().
	Logger *slog.Logger
}

// Server holds the dependencies of the handlers.
type Server struct {
	store *store.Store
	opts  Options
	log   *slog.Logger
}

// New returns the root http.Handler of the application.
func New(st *store.Store, opts Options) http.Handler {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	s := &Server{store: st, opts: opts, log: opts.Logger}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)

	mux.HandleFunc("GET /api/stages", s.handleListStages)
	mux.HandleFunc("GET /api/stages/{id}", s.handleGetStage)
	mux.HandleFunc("GET /api/progress", s.handleProgress)
	mux.HandleFunc("GET /api/runs", s.handleListRuns)
	mux.HandleFunc("POST /api/runs", s.handleCreateRun)
	mux.HandleFunc("GET /api/runs/{id}/photo", s.handleGetPhoto)
	mux.HandleFunc("PUT /api/runs/{id}/photo", s.handlePutPhoto)
	mux.HandleFunc("DELETE /api/runs/{id}/photo", s.handleDeletePhoto)
	mux.HandleFunc("GET /api/badges", s.handleBadges)
	mux.HandleFunc("GET /api/profile", s.handleGetProfile)
	mux.HandleFunc("PATCH /api/profile", s.handleUpdateProfile)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		respondError(w, http.StatusNotFound, "endpoint not found")
	})

	if opts.Static != nil {
		// Registered without a method so it does not conflict with "/api/".
		mux.Handle("/", staticHandler(opts.Static))
	}

	var h http.Handler = mux
	h = s.basicAuth(h)
	h = securityHeaders(h)
	h = s.recoverer(h)
	h = s.logRequests(h)
	return h
}

// staticHandler serves the embedded UI with simple cache rules: HTML, JS and
// CSS are revalidated on every load (so deploys show up immediately), while
// fonts and images are cached for a week.
func staticHandler(static fs.FS) http.Handler {
	files := http.FileServerFS(static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := r.URL.Path
		switch {
		case strings.HasPrefix(p, "/fonts/"), strings.HasPrefix(p, "/img/"), strings.HasPrefix(p, "/icons/"):
			w.Header().Set("Cache-Control", "public, max-age=604800")
		default:
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

// basicAuth enforces Options.Password, if set. /healthz stays open so load
// balancers (Fly.io, Docker) can probe it.
func (s *Server) basicAuth(next http.Handler) http.Handler {
	if s.opts.Password == "" {
		return next
	}
	want := []byte(s.opts.Password)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		_, pass, ok := r.BasicAuth()
		if !ok || subtle.ConstantTimeCompare([]byte(pass), want) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="SC25K", charset="UTF-8"`)
			respondError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// securityHeaders sets conservative defaults. The UI loads nothing from
// third parties, so a strict same-origin CSP works.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data: blob:; style-src 'self'; script-src 'self'; "+
				"worker-src 'self'; manifest-src 'self'; "+
				"connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}

// recoverer turns a handler panic into a 500 instead of a dropped connection.
func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.log.Error("panic", "path", r.URL.Path, "panic", v)
				respondError(w, http.StatusInternalServerError, "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// logRequests logs API calls and errors; successful static file requests are
// skipped to keep the log readable.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if !strings.HasPrefix(r.URL.Path, "/api/") && rec.status < 400 {
			return
		}
		s.log.Info("request",
			"method", r.Method, "path", r.URL.Path,
			"status", rec.status, "duration", time.Since(start).Round(time.Microsecond))
	})
}
