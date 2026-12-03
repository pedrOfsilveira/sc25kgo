package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	SetFastHashingForTests()
	os.Exit(m.Run())
}

func TestPasswordHashing(t *testing.T) {
	h, err := hashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !checkPassword(h, "correct horse") {
		t.Error("right password rejected")
	}
	if checkPassword(h, "wrong horse") {
		t.Error("wrong password accepted")
	}
	h2, _ := hashPassword("correct horse")
	if h == h2 {
		t.Error("hashes must be salted")
	}
	if checkPassword("garbage", "x") || checkPassword("", "") {
		t.Error("malformed hashes must never match")
	}
}

func TestSetupClaimsExistingProfile(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// History recorded before setup (e.g. upgraded single-profile install).
	if _, err := s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCompleted}); err != nil {
		t.Fatal(err)
	}
	if need, _ := s.NeedsSetup(ctx); !need {
		t.Fatal("fresh store should need setup")
	}
	p, err := s.Setup(ctx, "pedro", "secret1")
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != 1 || p.Name != "PEDRO" || !p.IsAdmin || p.XP != 115 {
		t.Errorf("setup profile = %+v", p)
	}
	if need, _ := s.NeedsSetup(ctx); need {
		t.Error("needs setup after setup")
	}
	var ve *ValidationError
	if _, err := s.Setup(ctx, "intruder", "secret2"); !errors.As(err, &ve) {
		t.Errorf("second setup err = %v, want ValidationError", err)
	}
}

// TestUpgradeFromSingleProfile builds a database as v0.1/v0.2 left it
// (migrations 0001–0002 with history) and checks that 0003 hands that history
// to user 1.
func TestUpgradeFromSingleProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	ctx := context.Background()

	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL,
		applied_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')))`)
	for i, name := range []string{"0001_init.sql", "0002_run_photos.sql"} {
		body, _ := migrationFS.ReadFile("migrations/" + name)
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		db.Exec("INSERT INTO schema_migrations (version, name) VALUES (?, ?)", i+1, name)
	}
	if err := (&Store{db: db}).seed(ctx, Plan()); err != nil {
		t.Fatal(err)
	}
	db.Exec("UPDATE profile SET name = 'OLDTIMER', xp = 115")
	db.Exec(`INSERT INTO runs (stage_id, status, completed_seconds, elapsed_seconds, progress, xp_earned, photo)
		VALUES (1, 'completed', 1800, 1800, 1, 115, 'old.jpg')`)
	db.Close()

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	defer s.Close()
	p, err := s.GetProgress(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if p.Profile.Name != "OLDTIMER" || p.Profile.XP != 115 || !p.Profile.IsAdmin || p.CompletedCount != 1 {
		t.Errorf("upgraded progress = %+v", p)
	}
	if photo, _ := s.RunPhoto(ctx, 1, 1); photo != "old.jpg" {
		t.Errorf("photo lost in upgrade: %q", photo)
	}
	if need, _ := s.NeedsSetup(ctx); !need {
		t.Error("upgraded install must go through setup to set a password")
	}
}

func TestAuthenticate(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.Setup(ctx, "pedro", "secret1"); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Authenticate(ctx, " Pedro ", "secret1"); err != nil || p.ID != 1 {
		t.Errorf("login (case-insensitive name) = %+v %v", p, err)
	}
	for _, c := range []struct{ name, pw string }{{"pedro", "nope!!"}, {"nobody", "secret1"}} {
		if _, err := s.Authenticate(ctx, c.name, c.pw); !errors.Is(err, ErrBadCredentials) {
			t.Errorf("Authenticate(%q) err = %v, want ErrBadCredentials", c.name, err)
		}
	}
}

func TestUsersAreIsolated(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	s.Setup(ctx, "pedro", "secret1")
	ana, err := s.CreateUser(ctx, "ana", "secret2", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser(ctx, "ANA", "secret3", false); err == nil {
		t.Error("duplicate (case-insensitive) name accepted")
	}

	run, err := s.RecordRun(ctx, ana.ID, RunInput{StageID: 1, Status: StatusCompleted})
	if err != nil {
		t.Fatal(err)
	}
	// Pedro's first clear of the same stage is not a repeat.
	if r, _ := s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCompleted}); r.IsRepeat {
		t.Error("another runner's history made this a repeat")
	}

	runs, _ := s.ListRuns(ctx, 1, 10)
	if len(runs) != 1 {
		t.Errorf("pedro sees %d runs, want 1", len(runs))
	}
	if _, err := s.RunPhoto(ctx, 1, run.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("pedro can read ana's run photo: %v", err)
	}
	if _, err := s.SetRunPhoto(ctx, 1, run.ID, "x.jpg"); !errors.Is(err, ErrNotFound) {
		t.Errorf("pedro can set ana's run photo: %v", err)
	}

	ranking, err := s.Ranking(ctx)
	if err != nil || len(ranking) != 2 {
		t.Fatalf("ranking = %+v %v", ranking, err)
	}
	if ranking[0].Cleared != 1 || ranking[0].XP != 115 {
		t.Errorf("ranking[0] = %+v", ranking[0])
	}
}

func TestDeleteUser(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	s.Setup(ctx, "pedro", "secret1")
	ana, _ := s.CreateUser(ctx, "ana", "secret2", false)
	run, _ := s.RecordRun(ctx, ana.ID, RunInput{StageID: 1, Status: StatusCompleted})
	s.SetRunPhoto(ctx, ana.ID, run.ID, "ana.jpg")
	tok, _ := s.CreateSession(ctx, ana.ID)

	photos, err := s.DeleteUser(ctx, ana.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(photos) != 1 || photos[0] != "ana.jpg" {
		t.Errorf("photos to delete = %v", photos)
	}
	if _, err := s.SessionUser(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Error("session survived user deletion")
	}
	var runs int
	s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM runs").Scan(&runs)
	if runs != 0 {
		t.Errorf("%d runs left after deleting their owner", runs)
	}

	var ve *ValidationError
	if _, err := s.DeleteUser(ctx, 1); !errors.As(err, &ve) {
		t.Errorf("deleting the last admin: err = %v, want ValidationError", err)
	}
}

func TestSessions(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	s.Setup(ctx, "pedro", "secret1")

	tok, err := s.CreateSession(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := s.SessionUser(ctx, tok); err != nil || p.ID != 1 {
		t.Fatalf("session user = %+v %v", p, err)
	}
	var stored string
	s.db.QueryRowContext(ctx, "SELECT token_hash FROM sessions").Scan(&stored)
	if stored == tok {
		t.Error("raw token stored in the database")
	}

	// Changing the password keeps this session and drops the others.
	other, _ := s.CreateSession(ctx, 1)
	if err := s.ChangePassword(ctx, 1, "secret1", "secret9", tok); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(ctx, tok); err != nil {
		t.Error("current session was logged out by a password change")
	}
	if _, err := s.SessionUser(ctx, other); !errors.Is(err, ErrNotFound) {
		t.Error("other session survived a password change")
	}
	if _, err := s.Authenticate(ctx, "pedro", "secret9"); err != nil {
		t.Errorf("new password rejected: %v", err)
	}

	if err := s.DeleteSession(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Error("session valid after logout")
	}

	// Expired sessions are rejected.
	s.db.ExecContext(ctx, "INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, 1, '2000-01-01T00:00:00Z')", tokenHash("old"))
	if _, err := s.SessionUser(ctx, "old"); !errors.Is(err, ErrNotFound) {
		t.Error("expired session accepted")
	}
}
