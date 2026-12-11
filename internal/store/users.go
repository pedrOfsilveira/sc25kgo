package store

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// SetFastHashingForTests lowers the password hashing cost. Only tests call it.
func SetFastHashingForTests() { pbkdf2Iterations = 1_000 }

// Accounts, passwords and login sessions.
//
// Passwords are hashed with PBKDF2-HMAC-SHA256 (Go standard library) using a
// random salt; the hash string records its parameters so they can be raised
// later without breaking existing logins. Session tokens are random 32-byte
// values; only their SHA-256 is stored.

// ErrBadCredentials is returned for an unknown name or a wrong password.
// Both cases return the same error so names can't be probed.
var ErrBadCredentials = errors.New("wrong name or password")

const (
	minPassword = 6
	maxPassword = 128
	// SessionTTL is how long a login lasts.
	SessionTTL = 180 * 24 * time.Hour
)

// pbkdf2Iterations follows the OWASP recommendation for PBKDF2-SHA256. It is
// a variable only so tests can lower it.
var pbkdf2Iterations = 600_000

// dummyHash is compared against when a name does not exist, so a failed login
// takes the same time either way.
var dummyHash = sync.OnceValue(func() string {
	h, err := hashPassword("not-a-real-password")
	if err != nil {
		panic(err)
	}
	return h
})

func validatePassword(pw string) error {
	if n := utf8.RuneCountInString(pw); n < minPassword || n > maxPassword {
		return invalid("password must be %d to %d characters", minPassword, maxPassword)
	}
	return nil
}

// hashPassword returns "pbkdf2-sha256$<iterations>$<salt>$<hash>" (base64).
func hashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, pw, salt, pbkdf2Iterations, 32)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdf2Iterations, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// checkPassword reports whether pw matches the stored hash.
func checkPassword(stored, pw string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[2])
	want, err2 := enc.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// NeedsSetup reports whether nobody has a password yet: a fresh install, or
// an upgrade from the single-profile version. The UI then shows the setup
// screen instead of the login screen.
func (s *Store) NeedsSetup(ctx context.Context) (bool, error) {
	var has bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM users WHERE password_hash <> '')").Scan(&has)
	return !has, err
}

// Setup claims the first admin account (the one that owns any pre-existing
// history) by giving it a name and password. It fails once anyone has a
// password, so it can't be used to take over an installed instance.
func (s *Store) Setup(ctx context.Context, name, password string) (Profile, error) {
	name, err := normalizeName(name)
	if err != nil {
		return Profile{}, err
	}
	if err := validatePassword(password); err != nil {
		return Profile{}, err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return Profile{}, err
	}

	var p Profile
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		var has bool
		if err := tx.QueryRowContext(ctx,
			"SELECT EXISTS (SELECT 1 FROM users WHERE password_hash <> '')").Scan(&has); err != nil {
			return err
		}
		if has {
			return invalid("setup is already done")
		}
		var id int
		err := tx.QueryRowContext(ctx, "SELECT id FROM users ORDER BY id LIMIT 1").Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			err = tx.QueryRowContext(ctx, "INSERT INTO users (name) VALUES (?) RETURNING id", name).Scan(&id)
		}
		if err != nil {
			return fmt.Errorf("find first user: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE users SET name = ?, password_hash = ?, is_admin = 1 WHERE id = ?", name, hash, id); err != nil {
			return fmt.Errorf("setup user: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key = 'setup_code'"); err != nil {
			return fmt.Errorf("clear setup code: %w", err)
		}
		p, err = getProfile(ctx, tx, id)
		return err
	})
	return p, err
}

// CreateUser adds a runner. Only admins should be allowed to call it.
func (s *Store) CreateUser(ctx context.Context, name, password string, isAdmin bool) (Profile, error) {
	name, err := normalizeName(name)
	if err != nil {
		return Profile{}, err
	}
	if err := validatePassword(password); err != nil {
		return Profile{}, err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return Profile{}, err
	}
	var id int
	err = s.db.QueryRowContext(ctx,
		"INSERT INTO users (name, password_hash, is_admin) VALUES (?, ?, ?) RETURNING id",
		name, hash, isAdmin).Scan(&id)
	if isUniqueViolation(err) {
		return Profile{}, invalid("that name is already taken")
	}
	if err != nil {
		return Profile{}, fmt.Errorf("create user: %w", err)
	}
	return s.GetProfile(ctx, id)
}

// ListUsers returns every runner ordered by name.
func (s *Store) ListUsers(ctx context.Context) ([]Profile, error) {
	rows, err := s.db.QueryContext(ctx, profileSelect+" ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()
	users := []Profile{}
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		users = append(users, p)
	}
	return users, rows.Err()
}

// DeleteUser removes a runner with all their runs and sessions, and returns
// the photo files that should be deleted from disk. The last admin can't be
// deleted.
func (s *Store) DeleteUser(ctx context.Context, id int) ([]string, error) {
	var photos []string
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var isAdmin bool
		err := tx.QueryRowContext(ctx, "SELECT is_admin FROM users WHERE id = ?", id).Scan(&isAdmin)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if isAdmin {
			var admins int
			if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE is_admin = 1").Scan(&admins); err != nil {
				return err
			}
			if admins <= 1 {
				return invalid("can't delete the last admin")
			}
		}

		rows, err := tx.QueryContext(ctx, "SELECT photo FROM runs WHERE user_id = ? AND photo <> ''", id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				rows.Close()
				return err
			}
			photos = append(photos, p)
		}
		rows.Close()

		// runs and sessions go too (ON DELETE CASCADE).
		_, err = tx.ExecContext(ctx, "DELETE FROM users WHERE id = ?", id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return photos, nil
}

// Authenticate checks a name and password and returns the runner.
func (s *Store) Authenticate(ctx context.Context, name, password string) (Profile, error) {
	var id int
	var hash string
	err := s.db.QueryRowContext(ctx,
		"SELECT id, password_hash FROM users WHERE name = ?", strings.TrimSpace(name)).Scan(&id, &hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Profile{}, fmt.Errorf("authenticate: %w", err)
	}
	if hash == "" { // unknown name, or no password set yet
		checkPassword(dummyHash(), password) // same cost as a real check
		return Profile{}, ErrBadCredentials
	}
	if !checkPassword(hash, password) {
		return Profile{}, ErrBadCredentials
	}
	return s.GetProfile(ctx, id)
}

// ChangePassword replaces a runner's password after checking the current
// one, and logs out their other sessions.
func (s *Store) ChangePassword(ctx context.Context, userID int, current, next string, keepToken string) error {
	if err := validatePassword(next); err != nil {
		return err
	}
	var hash string
	if err := s.db.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id = ?", userID).Scan(&hash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if !checkPassword(hash, current) {
		return invalid("current password is wrong")
	}
	newHash, err := hashPassword(next)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE users SET password_hash = ? WHERE id = ?", newHash, userID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			"DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?", userID, tokenHash(keepToken))
		return err
	})
}

// SetPassword lets an admin reset someone's password (logs them out everywhere).
func (s *Store) SetPassword(ctx context.Context, userID int, password string) error {
	if err := validatePassword(password); err != nil {
		return err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE users SET password_hash = ? WHERE id = ?", hash, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", userID)
		return err
	})
}

// --- Sessions ---------------------------------------------------------------

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// CreateSession starts a login session and returns its secret token.
func (s *Store) CreateSession(ctx context.Context, userID int) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := time.Now().UTC()
	expires := now.Add(SessionTTL).Format(time.RFC3339)
	// Opportunistic cleanup keeps the table small without a background job.
	if _, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at < ?", now.Format(time.RFC3339)); err != nil {
		return "", fmt.Errorf("purge sessions: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		"INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)",
		tokenHash(token), userID, expires); err != nil {
		return "", fmt.Errorf("create session: %w", err)
	}
	return token, nil
}

// SessionUser returns the runner logged in with token, or ErrNotFound when
// the token is unknown or expired.
func (s *Store) SessionUser(ctx context.Context, token string) (Profile, error) {
	if token == "" {
		return Profile{}, ErrNotFound
	}
	p, err := scanProfile(s.db.QueryRowContext(ctx, `
		SELECT u.id, u.name, u.xp, u.is_admin, u.sound_enabled, u.vibration_enabled, u.created_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ?`,
		tokenHash(token), time.Now().UTC().Format(time.RFC3339)))
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Profile{}, fmt.Errorf("session user: %w", err)
	}
	return p, err
}

// DeleteSession logs a token out.
func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", tokenHash(token))
	return err
}

// --- Ranking ----------------------------------------------------------------

// RankEntry is one line of the leaderboard.
type RankEntry struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	XP      int    `json:"xp"`
	Cleared int    `json:"cleared"` // distinct sessions completed
	Runs    int    `json:"runs"`
}

// Ranking returns every runner ordered by XP, then sessions cleared.
func (s *Store) Ranking(ctx context.Context) ([]RankEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT u.id, u.name, u.xp,
		       (SELECT COUNT(DISTINCT stage_id) FROM runs WHERE user_id = u.id AND status = 'completed'),
		       (SELECT COUNT(*) FROM runs WHERE user_id = u.id)
		FROM users u
		ORDER BY u.xp DESC, 4 DESC, u.name`)
	if err != nil {
		return nil, fmt.Errorf("ranking: %w", err)
	}
	defer rows.Close()
	out := []RankEntry{}
	for rows.Next() {
		var e RankEntry
		if err := rows.Scan(&e.ID, &e.Name, &e.XP, &e.Cleared, &e.Runs); err != nil {
			return nil, fmt.Errorf("scan ranking: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
