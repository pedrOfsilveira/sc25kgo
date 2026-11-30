package store

import "math"

// Run statuses. They match the CHECK constraint on runs.status.
const (
	StatusCompleted = "completed"
	StatusCanceled  = "canceled"
)

// StageXP is the XP a session is worth the first time it is completed:
// 100 base + 10 per week + 5 per day (week 1 day 1 = 115, week 9 day 3 = 205).
func StageXP(week, day int) int {
	return 100 + week*10 + day*5
}

// Reward computes the XP earned for a run. The rules are deterministic:
//
//   - completed, first time:  StageXP
//   - completed, repeat:      StageXP / 2
//   - canceled:               half of what completing would have paid,
//     scaled by progress (so finishing always pays more than quitting)
//
// progress is the fraction of the session's planned time that was done (0..1).
func Reward(week, day int, status string, progress float64, isRepeat bool) int {
	xp := StageXP(week, day)
	if isRepeat {
		xp /= 2
	}
	if status == StatusCanceled {
		progress = math.Max(0, math.Min(1, progress))
		xp = int(math.Floor(float64(xp) * progress / 2))
	}
	return xp
}
