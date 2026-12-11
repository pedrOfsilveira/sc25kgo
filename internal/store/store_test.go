package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// newTestStore opens a fresh database in a temporary directory.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestPlanIsValid(t *testing.T) {
	if err := ValidatePlan(Plan()); err != nil {
		t.Fatal(err)
	}
}

func TestValidatePlanRejectsBrokenPlans(t *testing.T) {
	broken := Plan()
	broken[0].Intervals = append([]Interval{{Run, 60}}, broken[0].Intervals...)
	if err := ValidatePlan(broken); err == nil {
		t.Error("expected error for plan not starting with warm-up")
	}
	if err := ValidatePlan(Plan()[:26]); err == nil {
		t.Error("expected error for 26 sessions")
	}
	bad := Plan()
	bad[3].Intervals[1].Duration = 0
	if err := ValidatePlan(bad); err == nil {
		t.Error("expected error for zero duration")
	}
}

func TestOpenSeedsAllSessions(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	stages, err := s.ListStages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 27 {
		t.Fatalf("got %d stages, want 27", len(stages))
	}
	first := stages[0]
	if first.ID != 1 || first.Week != 1 || first.Day != 1 {
		t.Errorf("first stage = %+v", first)
	}
	// Week 1: 5m warm-up + 8 × (60s + 90s) + 5m cool-down = 30 minutes.
	if first.TotalSeconds != 1800 || first.RunSeconds != 480 {
		t.Errorf("week 1 day 1 totals = %d/%d, want 1800/480", first.TotalSeconds, first.RunSeconds)
	}
	if last := stages[26]; last.Week != 9 || last.Day != 3 || last.RunSeconds != 1800 {
		t.Errorf("last stage = %+v", last)
	}

	st, err := s.GetStage(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Intervals) != 18 || st.Intervals[0].Type != Warmup || st.Intervals[17].Type != Cooldown {
		t.Errorf("week 1 day 1 intervals = %+v", st.Intervals)
	}
}

func TestReopenIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	ctx := context.Background()

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCompleted, ElapsedSeconds: 1800}); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s.Close()

	stages, _ := s.ListStages(ctx)
	if len(stages) != 27 {
		t.Errorf("got %d stages after reopen, want 27", len(stages))
	}
	runs, _ := s.ListRuns(ctx, 1, 10)
	if len(runs) != 1 {
		t.Errorf("got %d runs after reopen, want 1 (history must survive re-seed)", len(runs))
	}
}

func TestGetStageNotFound(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.GetStage(context.Background(), 99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestReward(t *testing.T) {
	tests := []struct {
		name     string
		week     int
		day      int
		status   string
		progress float64
		repeat   bool
		want     int
	}{
		{"first completion", 1, 1, StatusCompleted, 1, false, 115},
		{"repeat completion", 1, 1, StatusCompleted, 1, true, 57},
		{"last session", 9, 3, StatusCompleted, 1, false, 205},
		{"cancel halfway", 1, 1, StatusCanceled, 0.5, false, 28},
		{"cancel repeat halfway", 1, 1, StatusCanceled, 0.5, true, 14},
		{"cancel at start", 1, 1, StatusCanceled, 0, false, 0},
		{"cancel progress clamped", 1, 1, StatusCanceled, 3, false, 57},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Reward(tt.week, tt.day, tt.status, tt.progress, tt.repeat); got != tt.want {
				t.Errorf("Reward = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestRecordRunRulesAndProgress(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// Canceled halfway through week 1 day 1: partial XP, not completed.
	r, err := s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCanceled, CompletedSeconds: 900, ElapsedSeconds: 950})
	if err != nil {
		t.Fatal(err)
	}
	if r.XPEarned != 28 || r.Progress != 0.5 || r.IsRepeat {
		t.Errorf("canceled run = %+v", r)
	}

	p, _ := s.GetProgress(ctx, 1)
	if p.CompletedCount != 0 || p.NextStage == nil || p.NextStage.ID != 1 || p.Profile.XP != 28 {
		t.Errorf("progress after cancel = %+v", p)
	}

	// First completion: full XP, client-reported seconds are ignored.
	r, err = s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCompleted, CompletedSeconds: 5, ElapsedSeconds: 1810})
	if err != nil {
		t.Fatal(err)
	}
	if r.XPEarned != 115 || r.Progress != 1 || r.CompletedSeconds != 1800 || r.IsRepeat {
		t.Errorf("first completion = %+v", r)
	}

	// Repeat: half XP, progress unchanged.
	r, err = s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCompleted, ElapsedSeconds: 1800})
	if err != nil {
		t.Fatal(err)
	}
	if r.XPEarned != 57 || !r.IsRepeat {
		t.Errorf("repeat completion = %+v", r)
	}

	p, _ = s.GetProgress(ctx, 1)
	if p.CompletedCount != 1 || p.NextStage == nil || p.NextStage.ID != 2 {
		t.Errorf("progress after completion = %+v", p)
	}
	if p.Profile.XP != 28+115+57 || p.TotalRuns != 3 {
		t.Errorf("xp/runs = %d/%d", p.Profile.XP, p.TotalRuns)
	}

	runs, _ := s.ListRuns(ctx, 1, 10)
	if len(runs) != 3 || runs[0].ID != r.ID {
		t.Errorf("history not newest first: %+v", runs)
	}
}

// TestRecordRunRollsBack makes the XP update fail after the run row was
// inserted and checks that the transaction leaves no trace.
func TestRecordRunRollsBack(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	if _, err := s.db.ExecContext(ctx, `
		CREATE TRIGGER fail_xp BEFORE UPDATE OF xp ON users
		BEGIN SELECT RAISE(ABORT, 'injected failure'); END`); err != nil {
		t.Fatal(err)
	}

	_, err := s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCompleted, ElapsedSeconds: 1800})
	if err == nil {
		t.Fatal("expected RecordRun to fail")
	}

	var runs int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM runs").Scan(&runs); err != nil {
		t.Fatal(err)
	}
	if runs != 0 {
		t.Errorf("found %d runs after rollback, want 0", runs)
	}
	p, _ := s.GetProfile(ctx, 1)
	if p.XP != 0 {
		t.Errorf("xp = %d after rollback, want 0", p.XP)
	}

	// The store must still work once the failure is gone.
	if _, err := s.db.ExecContext(ctx, "DROP TRIGGER fail_xp"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCompleted}); err != nil {
		t.Fatalf("RecordRun after rollback: %v", err)
	}
}

func TestRecordRunAllDoneHasNoNextStage(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	for id := 1; id <= 27; id++ {
		if _, err := s.RecordRun(ctx, 1, RunInput{StageID: id, Status: StatusCompleted}); err != nil {
			t.Fatal(err)
		}
	}
	p, err := s.GetProgress(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if p.NextStage != nil || p.CompletedCount != 27 {
		t.Errorf("progress = %+v", p)
	}
}

func TestRecordRunValidation(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	cases := []RunInput{
		{StageID: 1, Status: "done"},
		{StageID: 1, Status: StatusCompleted, ElapsedSeconds: -1},
		{StageID: 1, Status: StatusCanceled, CompletedSeconds: -5},
		{StageID: 0, Status: StatusCompleted},
	}
	for _, in := range cases {
		var ve *ValidationError
		if _, err := s.RecordRun(ctx, 1, in); !errors.As(err, &ve) {
			t.Errorf("RecordRun(%+v) err = %v, want ValidationError", in, err)
		}
	}
	if _, err := s.RecordRun(ctx, 1, RunInput{StageID: 404, Status: StatusCompleted}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown stage err = %v, want ErrNotFound", err)
	}
	p, _ := s.GetProfile(ctx, 1)
	if p.XP != 0 {
		t.Errorf("xp changed by invalid runs: %d", p.XP)
	}
}

func TestUpdateProfile(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	name, off := "  speedy  ", false
	p, err := s.UpdateProfile(ctx, 1, ProfilePatch{Name: &name, SoundEnabled: &off})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "SPEEDY" || p.SoundEnabled || !p.VibrationEnabled {
		t.Errorf("profile = %+v", p)
	}

	empty := "   "
	var ve *ValidationError
	if _, err := s.UpdateProfile(ctx, 1, ProfilePatch{Name: &empty}); !errors.As(err, &ve) {
		t.Errorf("empty name err = %v, want ValidationError", err)
	}
}

func TestRecordRunIsIdempotent(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	in := RunInput{StageID: 1, Status: StatusCompleted, ElapsedSeconds: 1800, ClientID: "run-abc_123"}

	first, err := s.RecordRun(ctx, 1, in)
	if err != nil || first.Duplicate {
		t.Fatalf("first save = %+v %v", first, err)
	}
	again, err := s.RecordRun(ctx, 1, in)
	if err != nil {
		t.Fatal(err)
	}
	if !again.Duplicate || again.ID != first.ID || again.XPEarned != first.XPEarned {
		t.Errorf("retry = %+v, want the first run marked duplicate", again)
	}
	if p, _ := s.GetProfile(ctx, 1); p.XP != 115 {
		t.Errorf("xp = %d after a retry, want 115 (counted once)", p.XP)
	}
	if runs, _ := s.ListRuns(ctx, 1, 10); len(runs) != 1 {
		t.Errorf("%d runs stored, want 1", len(runs))
	}

	// The same id from another runner is a different run.
	other, err := s.CreateUser(ctx, "ana", "secret2", false)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := s.RecordRun(ctx, other.ID, in); err != nil || r.Duplicate {
		t.Errorf("other runner's save = %+v %v", r, err)
	}

	var ve *ValidationError
	if _, err := s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCompleted, ClientID: "no spaces!"}); !errors.As(err, &ve) {
		t.Errorf("bad clientId err = %v, want ValidationError", err)
	}
}

func TestRecordRunFinishTime(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	twoDaysAgo := now.Add(-48 * time.Hour).Format(time.RFC3339)

	r, err := s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCompleted, FinishedAt: twoDaysAgo})
	if err != nil {
		t.Fatal(err)
	}
	if r.CreatedAt != twoDaysAgo {
		t.Errorf("createdAt = %s, want the reported %s", r.CreatedAt, twoDaysAgo)
	}

	for _, bad := range []string{"", "yesterday", now.Add(time.Hour).Format(time.RFC3339), "2001-01-01T00:00:00Z"} {
		r, err := s.RecordRun(ctx, 1, RunInput{StageID: 2, Status: StatusCanceled, CompletedSeconds: 60, FinishedAt: bad})
		if err != nil {
			t.Fatal(err)
		}
		got, _ := time.Parse(time.RFC3339, r.CreatedAt)
		if d := got.Sub(now); d < -time.Minute || d > time.Minute {
			t.Errorf("finishedAt %q stored as %s, want about now", bad, r.CreatedAt)
		}
	}
}

func TestOfflineRunsSyncedOutOfOrder(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	later := now.Add(-1 * time.Hour).Format(time.RFC3339)
	earlier := now.Add(-26 * time.Hour).Format(time.RFC3339)

	// The newer run reaches the server first...
	if r, _ := s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCompleted, FinishedAt: later}); r.IsRepeat {
		t.Error("first synced run marked as repeat")
	}
	// ...then the older one: it was the real first clear, so it is no repeat,
	// and the newer run becomes the repeat (half XP).
	if r, _ := s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCompleted, FinishedAt: earlier}); r.IsRepeat {
		t.Error("older run synced late was marked as repeat")
	}
	runs, _ := s.ListRuns(ctx, 1, 10)
	if len(runs) != 2 || runs[0].CreatedAt != later {
		t.Fatalf("history not in finish order: %+v", runs)
	}
	if !runs[0].IsRepeat || runs[0].XPEarned != 57 || runs[1].IsRepeat || runs[1].XPEarned != 115 {
		t.Errorf("after the late sync: newer = %+v, older = %+v", runs[0], runs[1])
	}
	if p, _ := s.GetProfile(ctx, 1); p.XP != 115+57 {
		t.Errorf("xp = %d, want %d (as if synced in order)", p.XP, 115+57)
	}
}

func TestProgressLastCompletedAt(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if p, _ := s.GetProgress(ctx, 1); p.LastCompletedAt != nil {
		t.Errorf("no runs yet, lastCompletedAt = %v", *p.LastCompletedAt)
	}
	s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCanceled, CompletedSeconds: 600})
	if p, _ := s.GetProgress(ctx, 1); p.LastCompletedAt != nil {
		t.Error("a canceled run must not count as the last completed run")
	}
	r, _ := s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCompleted})
	if p, _ := s.GetProgress(ctx, 1); p.LastCompletedAt == nil || *p.LastCompletedAt != r.CreatedAt {
		t.Errorf("lastCompletedAt = %v, want %s", p.LastCompletedAt, r.CreatedAt)
	}
}
