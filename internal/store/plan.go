package store

import (
	"fmt"
	"strings"
)

// Interval types. They match the CHECK constraint on stage_cycles.type.
const (
	Warmup   = "warmup"
	Walk     = "walk"
	Run      = "run"
	Cooldown = "cooldown"
)

// Interval is one timed block of a session.
type Interval struct {
	Type     string `json:"type"`
	Duration int    `json:"duration"` // seconds
}

// PlannedSession is one entry of the training plan before it is stored.
type PlannedSession struct {
	Week      int
	Day       int
	Summary   string
	Intervals []Interval
}

// ID returns the deterministic database id of a session.
func (p PlannedSession) ID() int { return StageID(p.Week, p.Day) }

// Name is the display name, e.g. "Week 3 Day 2".
func (p PlannedSession) Name() string { return fmt.Sprintf("Week %d Day %d", p.Week, p.Day) }

// StageID maps week/day to the stable stage id (1..27).
func StageID(week, day int) int { return (week-1)*3 + day }

func run(s int) Interval  { return Interval{Run, s} }
func walk(s int) Interval { return Interval{Walk, s} }

// session wraps the given intervals with the standard 5-minute warm-up and
// 5-minute cool-down.
func session(week, day int, summary string, body ...Interval) PlannedSession {
	ivs := make([]Interval, 0, len(body)+2)
	ivs = append(ivs, Interval{Warmup, 300})
	ivs = append(ivs, body...)
	ivs = append(ivs, Interval{Cooldown, 300})
	return PlannedSession{Week: week, Day: day, Summary: summary, Intervals: ivs}
}

// repeat returns the block repeated n times.
func repeat(n int, block ...Interval) []Interval {
	out := make([]Interval, 0, n*len(block))
	for i := 0; i < n; i++ {
		out = append(out, block...)
	}
	return out
}

// sameEveryDay builds the three days of a week that repeats one workout.
func sameEveryDay(week int, summary string, body ...Interval) []PlannedSession {
	return []PlannedSession{
		session(week, 1, summary, body...),
		session(week, 2, summary, body...),
		session(week, 3, summary, body...),
	}
}

// Plan returns the full 9-week Couch to 5K program (27 sessions), the same
// program used by the original SC25K app (src/data/treinos.js).
func Plan() []PlannedSession {
	var p []PlannedSession
	p = append(p, sameEveryDay(1, "Run 60s, walk 90s ×8", repeat(8, run(60), walk(90))...)...)
	p = append(p, sameEveryDay(2, "Run 90s, walk 2m ×6", repeat(6, run(90), walk(120))...)...)
	p = append(p, sameEveryDay(3, "Run 90s, walk 90s, run 3m, walk 3m ×2",
		repeat(2, run(90), walk(90), run(180), walk(180))...)...)
	p = append(p, sameEveryDay(4, "Run 3m, walk 90s, run 5m, walk 2.5m ×2",
		repeat(2, run(180), walk(90), run(300), walk(150))...)...)
	p = append(p,
		session(5, 1, "Run 5m, walk 3m ×2, run 5m", run(300), walk(180), run(300), walk(180), run(300)),
		session(5, 2, "Run 8m, walk 5m, run 8m", run(480), walk(300), run(480)),
		session(5, 3, "Run 20m non-stop", run(1200)),
		session(6, 1, "Run 5m, walk 3m, run 8m, walk 3m, run 5m", run(300), walk(180), run(480), walk(180), run(300)),
		session(6, 2, "Run 10m, walk 3m, run 10m", run(600), walk(180), run(600)),
		session(6, 3, "Run 25m non-stop", run(1500)),
	)
	p = append(p, sameEveryDay(7, "Run 25m non-stop", run(1500))...)
	p = append(p, sameEveryDay(8, "Run 28m non-stop", run(1680))...)
	p = append(p, sameEveryDay(9, "Victory run: 30m non-stop", run(1800))...)
	return p
}

// ValidatePlan checks the invariants the app relies on: 27 unique sessions,
// valid interval types and durations, warm-up first and cool-down last.
func ValidatePlan(plan []PlannedSession) error {
	if len(plan) != 27 {
		return fmt.Errorf("plan has %d sessions, want 27", len(plan))
	}
	seen := map[int]bool{}
	for _, s := range plan {
		where := s.Name()
		if s.Week < 1 || s.Week > 9 || s.Day < 1 || s.Day > 3 {
			return fmt.Errorf("%s: week/day out of range", where)
		}
		if seen[s.ID()] {
			return fmt.Errorf("%s: duplicate session", where)
		}
		seen[s.ID()] = true
		if strings.TrimSpace(s.Summary) == "" {
			return fmt.Errorf("%s: empty summary", where)
		}
		if len(s.Intervals) < 3 {
			return fmt.Errorf("%s: needs warm-up, at least one interval and cool-down", where)
		}
		if s.Intervals[0].Type != Warmup {
			return fmt.Errorf("%s: first interval must be a warm-up", where)
		}
		if s.Intervals[len(s.Intervals)-1].Type != Cooldown {
			return fmt.Errorf("%s: last interval must be a cool-down", where)
		}
		for i, iv := range s.Intervals {
			switch iv.Type {
			case Warmup, Walk, Run, Cooldown:
			default:
				return fmt.Errorf("%s: interval %d has invalid type %q", where, i+1, iv.Type)
			}
			if iv.Duration <= 0 {
				return fmt.Errorf("%s: interval %d has non-positive duration", where, i+1)
			}
		}
	}
	return nil
}
