package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// StageSummary is a session without its intervals.
type StageSummary struct {
	ID           int    `json:"id"`
	Week         int    `json:"week"`
	Day          int    `json:"day"`
	Name         string `json:"name"`
	Summary      string `json:"summary"`
	TotalSeconds int    `json:"totalSeconds"`
	RunSeconds   int    `json:"runSeconds"`
	XP           int    `json:"xp"` // XP for a first completion
}

// Stage is a session with its intervals in execution order.
type Stage struct {
	StageSummary
	Intervals []Interval `json:"intervals"`
}

// Profile is a runner (a row of users) as the UI sees it.
type Profile struct {
	ID               int    `json:"id"`
	Name             string `json:"name"`
	XP               int    `json:"xp"`
	IsAdmin          bool   `json:"isAdmin"`
	SoundEnabled     bool   `json:"soundEnabled"`
	VibrationEnabled bool   `json:"vibrationEnabled"`
	CreatedAt        string `json:"createdAt"`
}

// ProfilePatch holds the optional fields of a profile update.
type ProfilePatch struct {
	Name             *string `json:"name"`
	SoundEnabled     *bool   `json:"soundEnabled"`
	VibrationEnabled *bool   `json:"vibrationEnabled"`
}

// RunInput is what the client reports when a workout ends.
type RunInput struct {
	StageID          int    `json:"stageId"`
	Status           string `json:"status"`           // "completed" or "canceled"
	CompletedSeconds int    `json:"completedSeconds"` // plan seconds done (ignored for completed)
	ElapsedSeconds   int    `json:"elapsedSeconds"`   // wall-clock seconds, pauses excluded
	ClientID         string `json:"clientId"`         // optional: random id for safe retries
	FinishedAt       string `json:"finishedAt"`       // optional RFC 3339: when the run ended
}

// RunRecord is a stored run.
type RunRecord struct {
	ID               int          `json:"id"`
	Stage            StageSummary `json:"stage"`
	Status           string       `json:"status"`
	CompletedSeconds int          `json:"completedSeconds"`
	ElapsedSeconds   int          `json:"elapsedSeconds"`
	Progress         float64      `json:"progress"`
	IsRepeat         bool         `json:"isRepeat"`
	XPEarned         int          `json:"xpEarned"`
	CreatedAt        string       `json:"createdAt"`
	PhotoURL         string       `json:"photoUrl,omitempty"`  // set when the run has a photo
	Duplicate        bool         `json:"duplicate,omitempty"` // this clientId was already saved
}

// photoURL is the API path that serves a run's photo. The query string
// changes whenever the photo is replaced, so browsers never show a stale one.
func photoURL(runID int, file string) string {
	if file == "" {
		return ""
	}
	return fmt.Sprintf("/api/runs/%d/photo?v=%s", runID, file)
}

// Progress summarises where a runner is in the program.
type Progress struct {
	Profile           Profile       `json:"profile"`
	CompletedStageIDs []int         `json:"completedStageIds"`
	CompletedCount    int           `json:"completedCount"`
	TotalCount        int           `json:"totalCount"`
	NextStage         *StageSummary `json:"nextStage"` // null when every session is done
	TotalRuns         int           `json:"totalRuns"`
	TotalRunSeconds   int           `json:"totalRunSeconds"` // elapsed time of all runs
	LastCompletedAt   *string       `json:"lastCompletedAt"` // most recent completed run, or null
}

// maxElapsed guards against garbage input (a run longer than 6 hours).
const maxElapsed = 6 * 60 * 60

const stageSummarySelect = `
	SELECT s.id, s.week, s.day, s.name, s.summary,
	       COALESCE(SUM(c.duration), 0),
	       COALESCE(SUM(CASE WHEN c.type = 'run' THEN c.duration END), 0)
	FROM stages s
	LEFT JOIN stage_cycles c ON c.stage_id = s.id`

type scanner interface{ Scan(dest ...any) error }

func scanStageSummary(row scanner) (StageSummary, error) {
	var st StageSummary
	err := row.Scan(&st.ID, &st.Week, &st.Day, &st.Name, &st.Summary, &st.TotalSeconds, &st.RunSeconds)
	st.XP = StageXP(st.Week, st.Day)
	return st, err
}

// ListStages returns all sessions ordered by week and day.
func (s *Store) ListStages(ctx context.Context) ([]StageSummary, error) {
	rows, err := s.db.QueryContext(ctx, stageSummarySelect+`
		GROUP BY s.id ORDER BY s.week, s.day`)
	if err != nil {
		return nil, fmt.Errorf("list stages: %w", err)
	}
	defer rows.Close()

	stages := []StageSummary{}
	for rows.Next() {
		st, err := scanStageSummary(rows)
		if err != nil {
			return nil, fmt.Errorf("scan stage: %w", err)
		}
		stages = append(stages, st)
	}
	return stages, rows.Err()
}

// GetStage returns one session with its intervals, or ErrNotFound.
func (s *Store) GetStage(ctx context.Context, id int) (Stage, error) {
	sum, err := scanStageSummary(s.db.QueryRowContext(ctx, stageSummarySelect+`
		WHERE s.id = ? GROUP BY s.id`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Stage{}, ErrNotFound
	}
	if err != nil {
		return Stage{}, fmt.Errorf("get stage %d: %w", id, err)
	}

	rows, err := s.db.QueryContext(ctx,
		"SELECT type, duration FROM stage_cycles WHERE stage_id = ? ORDER BY position", id)
	if err != nil {
		return Stage{}, fmt.Errorf("get cycles of stage %d: %w", id, err)
	}
	defer rows.Close()

	stage := Stage{StageSummary: sum, Intervals: []Interval{}}
	for rows.Next() {
		var iv Interval
		if err := rows.Scan(&iv.Type, &iv.Duration); err != nil {
			return Stage{}, fmt.Errorf("scan cycle: %w", err)
		}
		stage.Intervals = append(stage.Intervals, iv)
	}
	return stage, rows.Err()
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const profileSelect = `
	SELECT id, name, xp, is_admin, sound_enabled, vibration_enabled, created_at
	FROM users`

func scanProfile(row scanner) (Profile, error) {
	var p Profile
	err := row.Scan(&p.ID, &p.Name, &p.XP, &p.IsAdmin, &p.SoundEnabled, &p.VibrationEnabled, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Profile{}, ErrNotFound
	}
	return p, err
}

func getProfile(ctx context.Context, q querier, userID int) (Profile, error) {
	p, err := scanProfile(q.QueryRowContext(ctx, profileSelect+" WHERE id = ?", userID))
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Profile{}, fmt.Errorf("get profile %d: %w", userID, err)
	}
	return p, err
}

// GetProfile returns a runner's profile, or ErrNotFound.
func (s *Store) GetProfile(ctx context.Context, userID int) (Profile, error) {
	return getProfile(ctx, s.db, userID)
}

// normalizeName trims and upper-cases a display name and checks its length.
func normalizeName(name string) (string, error) {
	name = strings.ToUpper(strings.TrimSpace(name))
	if n := utf8.RuneCountInString(name); n < 1 || n > 24 {
		return "", invalid("name must be 1 to 24 characters")
	}
	return name, nil
}

// isUniqueViolation reports a UNIQUE constraint failure (duplicate name).
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// UpdateProfile applies the non-nil fields of patch and returns the result.
func (s *Store) UpdateProfile(ctx context.Context, userID int, patch ProfilePatch) (Profile, error) {
	if patch.Name != nil {
		name, err := normalizeName(*patch.Name)
		if err != nil {
			return Profile{}, err
		}
		patch.Name = &name
	}

	var p Profile
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			UPDATE users SET
				name              = COALESCE(?, name),
				sound_enabled     = COALESCE(?, sound_enabled),
				vibration_enabled = COALESCE(?, vibration_enabled)
			WHERE id = ?`,
			patch.Name, patch.SoundEnabled, patch.VibrationEnabled, userID,
		); err != nil {
			if isUniqueViolation(err) {
				return invalid("that name is already taken")
			}
			return fmt.Errorf("update profile: %w", err)
		}
		var err error
		p, err = getProfile(ctx, tx, userID)
		return err
	})
	return p, err
}

// Limits for the optional fields of RunInput.
const (
	maxClientIDLen = 64
	maxBackdate    = 365 * 24 * time.Hour // older finish times are replaced by "now"
	maxClockSkew   = 5 * time.Minute      // tolerated phone clock running ahead
)

// runFinishTime turns the client's finishedAt into the stored timestamp. A
// run synced days later keeps the day it was really done; a missing, garbled
// or implausible time falls back to the server clock.
func runFinishTime(finishedAt string, now time.Time) string {
	if t, err := time.Parse(time.RFC3339, finishedAt); err == nil {
		if t.Before(now.Add(maxClockSkew)) && t.After(now.Add(-maxBackdate)) {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return now.UTC().Format(time.RFC3339)
}

func validClientID(id string) bool {
	if len(id) > maxClientIDLen {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// RecordRun validates a finished workout, computes its reward and stores it
// for userID. The run insert and the XP update happen in one transaction.
//
// When in.ClientID was already used by this runner, nothing is written: the
// stored run is returned with Duplicate set, so retries are safe.
func (s *Store) RecordRun(ctx context.Context, userID int, in RunInput) (RunRecord, error) {
	if in.Status != StatusCompleted && in.Status != StatusCanceled {
		return RunRecord{}, invalid(`status must be "completed" or "canceled"`)
	}
	if in.ElapsedSeconds < 0 || in.ElapsedSeconds > maxElapsed {
		return RunRecord{}, invalid("elapsedSeconds must be between 0 and %d", maxElapsed)
	}
	if in.CompletedSeconds < 0 {
		return RunRecord{}, invalid("completedSeconds must not be negative")
	}
	if in.StageID <= 0 {
		return RunRecord{}, invalid("stageId is required")
	}
	if !validClientID(in.ClientID) {
		return RunRecord{}, invalid("clientId must be up to %d letters, digits, - or _", maxClientIDLen)
	}

	stage, err := s.GetStage(ctx, in.StageID)
	if err != nil {
		return RunRecord{}, err
	}

	// The server, not the client, decides how much of the plan was done.
	completed := min(in.CompletedSeconds, stage.TotalSeconds)
	if in.Status == StatusCompleted {
		completed = stage.TotalSeconds
	}
	progress := float64(completed) / float64(stage.TotalSeconds)

	rec := RunRecord{
		Stage:            stage.StageSummary,
		Status:           in.Status,
		CompletedSeconds: completed,
		ElapsedSeconds:   in.ElapsedSeconds,
		Progress:         progress,
		CreatedAt:        runFinishTime(in.FinishedAt, time.Now()),
	}
	var clientID any // NULL when the client sent none
	if in.ClientID != "" {
		clientID = in.ClientID
	}

	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if in.ClientID != "" {
			var existing int
			err := tx.QueryRowContext(ctx,
				"SELECT id FROM runs WHERE user_id = ? AND client_id = ?", userID, in.ClientID).Scan(&existing)
			if err == nil {
				rec, err = getRun(ctx, tx, userID, existing)
				rec.Duplicate = true
				return err
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("check client id: %w", err)
			}
		}

		// A repeat only if the session was cleared before this run finished
		// (matters when offline runs are synced out of order).
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (SELECT 1 FROM runs
			               WHERE user_id = ? AND stage_id = ? AND status = 'completed'
			                 AND created_at <= ?)`,
			userID, stage.ID, rec.CreatedAt,
		).Scan(&rec.IsRepeat); err != nil {
			return fmt.Errorf("check repeat: %w", err)
		}
		rec.XPEarned = Reward(stage.Week, stage.Day, in.Status, progress, rec.IsRepeat)

		if err := tx.QueryRowContext(ctx, `
			INSERT INTO runs (user_id, stage_id, status, completed_seconds, elapsed_seconds,
			                  progress, is_repeat, xp_earned, created_at, client_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			RETURNING id`,
			userID, stage.ID, rec.Status, rec.CompletedSeconds, rec.ElapsedSeconds,
			rec.Progress, rec.IsRepeat, rec.XPEarned, rec.CreatedAt, clientID,
		).Scan(&rec.ID); err != nil {
			return fmt.Errorf("insert run: %w", err)
		}

		res, err := tx.ExecContext(ctx, "UPDATE users SET xp = xp + ? WHERE id = ?", rec.XPEarned, userID)
		if err != nil {
			return fmt.Errorf("add xp: %w", err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		if rec.Status == StatusCompleted {
			return demoteLaterRuns(ctx, tx, userID, stage.StageSummary, rec.CreatedAt)
		}
		return nil
	})
	if err != nil {
		return RunRecord{}, err
	}
	return rec, nil
}

// demoteLaterRuns handles a completed run that arrives after newer runs of
// the same session (offline runs synced out of order). Those newer runs were
// saved as first clears, but they happened after this one, so they are
// repeats: mark them so and take back the XP they were overpaid.
func demoteLaterRuns(ctx context.Context, tx *sql.Tx, userID int, stage StageSummary, finishedAt string) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, status, progress, xp_earned FROM runs
		WHERE user_id = ? AND stage_id = ? AND is_repeat = 0 AND created_at > ?`,
		userID, stage.ID, finishedAt)
	if err != nil {
		return fmt.Errorf("find later runs: %w", err)
	}
	type later struct {
		id       int
		status   string
		progress float64
		xp       int
	}
	var runs []later
	for rows.Next() {
		var r later
		if err := rows.Scan(&r.id, &r.status, &r.progress, &r.xp); err != nil {
			rows.Close()
			return fmt.Errorf("scan later run: %w", err)
		}
		runs = append(runs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	delta := 0
	for _, r := range runs {
		xp := Reward(stage.Week, stage.Day, r.status, r.progress, true)
		if _, err := tx.ExecContext(ctx,
			"UPDATE runs SET is_repeat = 1, xp_earned = ? WHERE id = ?", xp, r.id); err != nil {
			return fmt.Errorf("demote run %d: %w", r.id, err)
		}
		delta += xp - r.xp
	}
	if delta != 0 {
		if _, err := tx.ExecContext(ctx,
			"UPDATE users SET xp = MAX(0, xp + ?) WHERE id = ?", delta, userID); err != nil {
			return fmt.Errorf("adjust xp: %w", err)
		}
	}
	return nil
}

const runSelect = `
	SELECT r.id, r.status, r.completed_seconds, r.elapsed_seconds, r.progress,
	       r.is_repeat, r.xp_earned, r.created_at, r.photo,
	       s.id, s.week, s.day, s.name, s.summary,
	       (SELECT COALESCE(SUM(duration), 0) FROM stage_cycles WHERE stage_id = s.id),
	       (SELECT COALESCE(SUM(duration), 0) FROM stage_cycles WHERE stage_id = s.id AND type = 'run')
	FROM runs r JOIN stages s ON s.id = r.stage_id`

func scanRun(row scanner) (RunRecord, error) {
	var r RunRecord
	var photo string
	if err := row.Scan(&r.ID, &r.Status, &r.CompletedSeconds, &r.ElapsedSeconds, &r.Progress,
		&r.IsRepeat, &r.XPEarned, &r.CreatedAt, &photo,
		&r.Stage.ID, &r.Stage.Week, &r.Stage.Day, &r.Stage.Name, &r.Stage.Summary,
		&r.Stage.TotalSeconds, &r.Stage.RunSeconds,
	); err != nil {
		return RunRecord{}, err
	}
	r.Stage.XP = StageXP(r.Stage.Week, r.Stage.Day)
	r.PhotoURL = photoURL(r.ID, photo)
	return r, nil
}

func getRun(ctx context.Context, q querier, userID, runID int) (RunRecord, error) {
	r, err := scanRun(q.QueryRowContext(ctx, runSelect+" WHERE r.user_id = ? AND r.id = ?", userID, runID))
	if errors.Is(err, sql.ErrNoRows) {
		return RunRecord{}, ErrNotFound
	}
	if err != nil {
		return RunRecord{}, fmt.Errorf("get run %d: %w", runID, err)
	}
	return r, nil
}

// ListRuns returns a runner's most recent runs, newest first.
func (s *Store) ListRuns(ctx context.Context, userID, limit int) ([]RunRecord, error) {
	rows, err := s.db.QueryContext(ctx, runSelect+`
		WHERE r.user_id = ?
		ORDER BY r.created_at DESC, r.id DESC
		LIMIT ?`, userID, limit)
	if err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	defer rows.Close()

	runs := []RunRecord{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, fmt.Errorf("scan run: %w", err)
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}

// RunPhoto returns the photo file name of one of userID's runs ("" if it has
// none), or ErrNotFound if the run does not exist or belongs to someone else.
func (s *Store) RunPhoto(ctx context.Context, userID, runID int) (string, error) {
	var photo string
	err := s.db.QueryRowContext(ctx,
		"SELECT photo FROM runs WHERE id = ? AND user_id = ?", runID, userID).Scan(&photo)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("get photo of run %d: %w", runID, err)
	}
	return photo, nil
}

// SetRunPhoto records the photo file name of one of userID's runs ("" removes
// it) and returns the photo URL, or ErrNotFound.
func (s *Store) SetRunPhoto(ctx context.Context, userID, runID int, file string) (string, error) {
	res, err := s.db.ExecContext(ctx,
		"UPDATE runs SET photo = ? WHERE id = ? AND user_id = ?", file, runID, userID)
	if err != nil {
		return "", fmt.Errorf("set photo of run %d: %w", runID, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return "", err
	} else if n == 0 {
		return "", ErrNotFound
	}
	return photoURL(runID, file), nil
}

// GetProgress returns a runner's profile, cleared sessions and next session.
func (s *Store) GetProgress(ctx context.Context, userID int) (Progress, error) {
	p := Progress{CompletedStageIDs: []int{}}

	var err error
	if p.Profile, err = s.GetProfile(ctx, userID); err != nil {
		return Progress{}, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT stage_id FROM runs
		WHERE user_id = ? AND status = 'completed' ORDER BY stage_id`, userID)
	if err != nil {
		return Progress{}, fmt.Errorf("completed stages: %w", err)
	}
	done := map[int]bool{}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return Progress{}, fmt.Errorf("scan completed stage: %w", err)
		}
		done[id] = true
		p.CompletedStageIDs = append(p.CompletedStageIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Progress{}, err
	}
	p.CompletedCount = len(p.CompletedStageIDs)

	if err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*), COALESCE(SUM(elapsed_seconds), 0) FROM runs WHERE user_id = ?", userID,
	).Scan(&p.TotalRuns, &p.TotalRunSeconds); err != nil {
		return Progress{}, fmt.Errorf("run totals: %w", err)
	}
	if err := s.db.QueryRowContext(ctx,
		"SELECT MAX(created_at) FROM runs WHERE user_id = ? AND status = 'completed'", userID,
	).Scan(&p.LastCompletedAt); err != nil {
		return Progress{}, fmt.Errorf("last completed run: %w", err)
	}

	stages, err := s.ListStages(ctx)
	if err != nil {
		return Progress{}, err
	}
	p.TotalCount = len(stages)
	for _, st := range stages {
		if !done[st.ID] {
			st := st
			p.NextStage = &st
			break
		}
	}
	return p, nil
}
