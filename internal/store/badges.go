package store

import (
	"context"
	"fmt"
	"time"
)

// Badges (achievements) are derived from the run history every time they are
// requested; nothing extra is stored. That keeps them consistent with the
// data by construction and lets the rules change without a migration: a new
// badge is simply unlocked retroactively if the history already qualifies.
//
// Names and descriptions are not here: the UI translates badge ids.

// Badge is one achievement and how close the runner is to it.
type Badge struct {
	ID         string `json:"id"`
	Unlocked   bool   `json:"unlocked"`
	UnlockedAt string `json:"unlockedAt,omitempty"` // time of the run that unlocked it
	Progress   int    `json:"progress"`             // capped at Goal
	Goal       int    `json:"goal"`
}

// badgeRun is the slice of a run the rules need, in chronological order.
type badgeRun struct {
	StageID   int
	Week      int
	Status    string
	Elapsed   int
	XP        int
	HasPhoto  bool
	CreatedAt string
}

// badgeRule computes the current value of a badge's counter after each run.
type badgeRule struct {
	id    string
	goal  int
	value func(s *badgeState) int
}

// badgeState accumulates history while walking the runs in order.
type badgeState struct {
	completedRuns  int
	cleared        map[int]bool // stage ids with at least one completed run
	canceled       map[int]bool // stage ids with at least one canceled run
	comebacks      int          // completions of a stage that was canceled before
	photos         int
	movingSeconds  int
	xp             int
	completedTimes []time.Time
	bestWeekBurst  int // most completed runs inside any 7-day window
}

func (s *badgeState) clearedInWeek(week int) int {
	n := 0
	for d := 1; d <= 3; d++ {
		if s.cleared[StageID(week, d)] {
			n++
		}
	}
	return n
}

// badgeRules is the ordered catalogue shown in the UI.
var badgeRules = []badgeRule{
	{"first-run", 1, func(s *badgeState) int { return s.completedRuns }},
	{"week-1", 3, func(s *badgeState) int { return s.clearedInWeek(1) }},
	{"on-fire", 3, func(s *badgeState) int { return s.bestWeekBurst }},
	{"comeback", 1, func(s *badgeState) int { return s.comebacks }},
	{"regular", 10, func(s *badgeState) int { return s.completedRuns }},
	{"twenty-minutes", 1, func(s *badgeState) int { return b2i(s.cleared[StageID(5, 3)]) }},
	{"halfway", 14, func(s *badgeState) int { return len(s.cleared) }},
	{"photographer", 5, func(s *badgeState) int { return s.photos }},
	{"xp-1000", 1000, func(s *badgeState) int { return s.xp }},
	{"ten-hours", 600, func(s *badgeState) int { return s.movingSeconds / 60 }}, // minutes
	{"five-k", 27, func(s *badgeState) int { return len(s.cleared) }},
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// EvaluateBadges replays runs (oldest first) through the rules.
func EvaluateBadges(runs []badgeRun) []Badge {
	st := &badgeState{cleared: map[int]bool{}, canceled: map[int]bool{}}
	badges := make([]Badge, len(badgeRules))
	for i, r := range badgeRules {
		badges[i] = Badge{ID: r.id, Goal: r.goal}
	}

	for _, run := range runs {
		st.movingSeconds += run.Elapsed
		st.xp += run.XP
		if run.HasPhoto {
			st.photos++
		}
		switch run.Status {
		case StatusCompleted:
			st.completedRuns++
			if st.canceled[run.StageID] && !st.cleared[run.StageID] {
				st.comebacks++
			}
			st.cleared[run.StageID] = true
			if t, err := time.Parse(time.RFC3339, run.CreatedAt); err == nil {
				st.completedTimes = append(st.completedTimes, t)
				n := 0
				for _, prev := range st.completedTimes {
					if t.Sub(prev) < 7*24*time.Hour {
						n++
					}
				}
				st.bestWeekBurst = max(st.bestWeekBurst, n)
			}
		case StatusCanceled:
			st.canceled[run.StageID] = true
		}

		for i, rule := range badgeRules {
			if !badges[i].Unlocked && rule.value(st) >= rule.goal {
				badges[i].Unlocked = true
				badges[i].UnlockedAt = run.CreatedAt
			}
		}
	}

	for i, rule := range badgeRules {
		badges[i].Progress = min(rule.value(st), rule.goal)
	}
	return badges
}

// Badges returns every badge of a runner with its unlock state and progress.
func (s *Store) Badges(ctx context.Context, userID int) ([]Badge, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.stage_id, s.week, r.status, r.elapsed_seconds, r.xp_earned,
		       r.photo <> '', r.created_at
		FROM runs r JOIN stages s ON s.id = r.stage_id
		WHERE r.user_id = ?
		ORDER BY r.created_at, r.id`, userID)
	if err != nil {
		return nil, fmt.Errorf("badge runs: %w", err)
	}
	defer rows.Close()

	var runs []badgeRun
	for rows.Next() {
		var r badgeRun
		if err := rows.Scan(&r.StageID, &r.Week, &r.Status, &r.Elapsed, &r.XP, &r.HasPhoto, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan badge run: %w", err)
		}
		runs = append(runs, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return EvaluateBadges(runs), nil
}

// NewlyUnlocked returns the ids unlocked in after but not in before.
func NewlyUnlocked(before, after []Badge) []string {
	was := map[string]bool{}
	for _, b := range before {
		was[b.ID] = b.Unlocked
	}
	out := []string{}
	for _, b := range after {
		if b.Unlocked && !was[b.ID] {
			out = append(out, b.ID)
		}
	}
	return out
}
