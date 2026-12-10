// Package store owns all SQLite access for SC25K: opening the database,
// applying the embedded migrations, seeding the training plan, and the
// queries used by the HTTP layer.
//
// The database is a single file. It is opened with one connection
// (SetMaxOpenConns(1)), which serialises writes and keeps the code free of
// SQLITE_BUSY handling; for a personal app that is more than fast enough.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, registers "sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

// ValidationError is returned for input the caller should fix (HTTP 400).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, args ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, args...)}
}

// Store is a handle to the SC25K database.
type Store struct {
	db *sql.DB
}

// Open opens (or creates) the database at path, applies pending migrations
// and seeds the training plan. The parent directory is created if needed.
func Open(ctx context.Context, path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create data dir: %w", err)
		}
	}

	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=foreign_keys(1)" +
		"&_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(1)

	s := &Store{db: db}
	if err := s.init(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) init(ctx context.Context) error {
	if err := s.db.PingContext(ctx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	var fk bool
	if err := s.db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if !fk {
		return errors.New("sqlite foreign keys are disabled")
	}
	if err := s.migrate(ctx); err != nil {
		return err
	}
	return s.seed(ctx, Plan())
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Ping reports whether the database is reachable (used by /healthz).
func (s *Store) Ping(ctx context.Context) error {
	var one int
	return s.db.QueryRowContext(ctx, "SELECT 1").Scan(&one)
}

// migrate applies every migrations/NNNN_name.sql file whose version is not yet
// recorded in schema_migrations, in order, each in its own transaction.
// Migrations are append-only: never edit a file that has been released.
func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    INTEGER PRIMARY KEY,
			name       TEXT NOT NULL,
			applied_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
		)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	for _, e := range entries {
		name := e.Name()
		prefix, _, ok := strings.Cut(name, "_")
		version, err := strconv.Atoi(prefix)
		if !ok || err != nil {
			return fmt.Errorf("migration %q: name must look like 0001_description.sql", name)
		}

		var applied bool
		if err := s.db.QueryRowContext(ctx,
			"SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = ?)", version,
		).Scan(&applied); err != nil {
			return fmt.Errorf("check migration %d: %w", version, err)
		}
		if applied {
			continue
		}

		body, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return fmt.Errorf("read migration %q: %w", name, err)
		}
		if err := s.inTx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, string(body)); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx,
				"INSERT INTO schema_migrations (version, name) VALUES (?, ?)", version, name)
			return err
		}); err != nil {
			return fmt.Errorf("apply migration %q: %w", name, err)
		}
	}
	return nil
}

// seed upserts every session of the plan and rewrites its intervals. It is
// idempotent and runs on every start; run history is never touched.
func (s *Store) seed(ctx context.Context, plan []PlannedSession) error {
	if err := ValidatePlan(plan); err != nil {
		return fmt.Errorf("invalid training plan: %w", err)
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		for _, p := range plan {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO stages (id, week, day, name, summary) VALUES (?, ?, ?, ?, ?)
				ON CONFLICT (id) DO UPDATE SET
					week = excluded.week, day = excluded.day,
					name = excluded.name, summary = excluded.summary`,
				p.ID(), p.Week, p.Day, p.Name(), p.Summary,
			); err != nil {
				return fmt.Errorf("seed stage %s: %w", p.Name(), err)
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM stage_cycles WHERE stage_id = ?", p.ID()); err != nil {
				return fmt.Errorf("clear cycles of %s: %w", p.Name(), err)
			}
			for i, iv := range p.Intervals {
				if _, err := tx.ExecContext(ctx,
					"INSERT INTO stage_cycles (stage_id, position, type, duration) VALUES (?, ?, ?, ?)",
					p.ID(), i+1, iv.Type, iv.Duration,
				); err != nil {
					return fmt.Errorf("seed cycle %d of %s: %w", i+1, p.Name(), err)
				}
			}
		}
		return nil
	})
}

// inTx runs fn inside a transaction, committing on success and rolling back
// on error.
func (s *Store) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Backup writes a consistent copy of the whole database to path, which must
// not exist yet. It uses VACUUM INTO, so it is safe while the app is running
// and the copy is compact (no WAL file next to it).
func (s *Store) Backup(ctx context.Context, path string) error {
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return fmt.Errorf("backup database: %w", err)
	}
	return nil
}
