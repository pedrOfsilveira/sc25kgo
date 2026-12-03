package store

import (
	"context"
	"testing"
	"time"
)

// at returns an RFC 3339 timestamp `days` days after a fixed start.
func at(days float64) string {
	start := time.Date(2026, 1, 1, 7, 0, 0, 0, time.UTC)
	return start.Add(time.Duration(days * 24 * float64(time.Hour))).Format(time.RFC3339)
}

func done(stage int, day float64) badgeRun {
	week := (stage-1)/3 + 1
	return badgeRun{StageID: stage, Week: week, Status: StatusCompleted, Elapsed: 1800, XP: 100, CreatedAt: at(day)}
}

func badgeByID(t *testing.T, badges []Badge, id string) Badge {
	t.Helper()
	for _, b := range badges {
		if b.ID == id {
			return b
		}
	}
	t.Fatalf("badge %q not found", id)
	return Badge{}
}

func TestEvaluateBadgesEmpty(t *testing.T) {
	badges := EvaluateBadges(nil)
	if len(badges) != len(badgeRules) {
		t.Fatalf("got %d badges, want %d", len(badges), len(badgeRules))
	}
	for _, b := range badges {
		if b.Unlocked || b.Progress != 0 || b.Goal <= 0 {
			t.Errorf("fresh badge %+v", b)
		}
	}
}

func TestEvaluateBadgesRules(t *testing.T) {
	runs := []badgeRun{
		done(1, 0),
		{StageID: 2, Week: 1, Status: StatusCanceled, Elapsed: 600, XP: 10, CreatedAt: at(2)},
		done(2, 4), // comeback (stage 2 was canceled before); only 2 completions in 7 days
		done(3, 10),
	}
	b := EvaluateBadges(runs)

	if fr := badgeByID(t, b, "first-run"); !fr.Unlocked || fr.UnlockedAt != at(0) {
		t.Errorf("first-run = %+v", fr)
	}
	if cb := badgeByID(t, b, "comeback"); !cb.Unlocked || cb.UnlockedAt != at(4) {
		t.Errorf("comeback = %+v", cb)
	}
	if w1 := badgeByID(t, b, "week-1"); !w1.Unlocked || w1.UnlockedAt != at(10) || w1.Progress != 3 {
		t.Errorf("week-1 = %+v", w1)
	}
	if of := badgeByID(t, b, "on-fire"); of.Unlocked || of.Progress != 2 {
		t.Errorf("on-fire should need 3 runs in 7 days: %+v", of)
	}
	if xp := badgeByID(t, b, "xp-1000"); xp.Unlocked || xp.Progress != 310 {
		t.Errorf("xp-1000 = %+v", xp)
	}
	if h := badgeByID(t, b, "halfway"); h.Progress != 3 || h.Goal != 14 {
		t.Errorf("halfway = %+v", h)
	}
	// 3×1800 + 600 seconds = 100 minutes
	if th := badgeByID(t, b, "ten-hours"); th.Progress != 100 {
		t.Errorf("ten-hours = %+v", th)
	}
}

func TestEvaluateBadgesOnFireAndRepeats(t *testing.T) {
	runs := []badgeRun{done(1, 0), done(1, 1), done(1, 6.5)} // repeats count as runs
	b := EvaluateBadges(runs)
	if of := badgeByID(t, b, "on-fire"); !of.Unlocked || of.UnlockedAt != at(6.5) {
		t.Errorf("on-fire = %+v", of)
	}
	if cb := badgeByID(t, b, "comeback"); cb.Unlocked {
		t.Error("comeback needs a canceled run first")
	}
	if h := badgeByID(t, b, "halfway"); h.Progress != 1 {
		t.Errorf("repeats must not count as new sessions: %+v", h)
	}
}

func TestEvaluateBadgesAllCleared(t *testing.T) {
	var runs []badgeRun
	for id := 1; id <= 27; id++ {
		r := done(id, float64(id*2))
		r.HasPhoto = id <= 5
		runs = append(runs, r)
	}
	for _, b := range EvaluateBadges(runs) {
		if b.ID == "ten-hours" { // 27 × 30 min = 13.5 h → unlocked too
			if !b.Unlocked {
				t.Errorf("ten-hours = %+v", b)
			}
			continue
		}
		if b.ID == "comeback" || b.ID == "on-fire" {
			continue // need cancels / denser runs
		}
		if !b.Unlocked || b.Progress != b.Goal {
			t.Errorf("%s not unlocked after the full program: %+v", b.ID, b)
		}
	}
}

func TestNewlyUnlocked(t *testing.T) {
	before := EvaluateBadges(nil)
	after := EvaluateBadges([]badgeRun{done(1, 0)})
	got := NewlyUnlocked(before, after)
	if len(got) != 1 || got[0] != "first-run" {
		t.Errorf("NewlyUnlocked = %v", got)
	}
	if got := NewlyUnlocked(after, after); len(got) != 0 {
		t.Errorf("no change should unlock nothing, got %v", got)
	}
}

func TestStoreBadges(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.RecordRun(ctx, 1, RunInput{StageID: 1, Status: StatusCompleted, ElapsedSeconds: 1800}); err != nil {
		t.Fatal(err)
	}
	badges, err := s.Badges(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if fr := badgeByID(t, badges, "first-run"); !fr.Unlocked {
		t.Errorf("first-run = %+v", fr)
	}
}
