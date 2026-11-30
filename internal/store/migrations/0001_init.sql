-- 0001_init: initial schema for the single-profile MVP.
--
-- Timestamps are stored as RFC 3339 UTC text (e.g. 2026-11-30T12:00:00Z) so
-- they sort correctly and are readable with the sqlite3 CLI.

-- The local runner. There is exactly one row (id = 1).
CREATE TABLE profile (
    id                INTEGER PRIMARY KEY CHECK (id = 1),
    name              TEXT    NOT NULL DEFAULT 'RUNNER'
                      CHECK (length(trim(name)) BETWEEN 1 AND 24),
    xp                INTEGER NOT NULL DEFAULT 0 CHECK (xp >= 0),
    sound_enabled     INTEGER NOT NULL DEFAULT 1 CHECK (sound_enabled IN (0, 1)),
    vibration_enabled INTEGER NOT NULL DEFAULT 1 CHECK (vibration_enabled IN (0, 1)),
    created_at        TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

INSERT INTO profile (id) VALUES (1);

-- One row per C25K session (9 weeks x 3 days). Ids are deterministic:
-- id = (week - 1) * 3 + day, so they stay stable across re-seeds.
CREATE TABLE stages (
    id      INTEGER PRIMARY KEY,
    week    INTEGER NOT NULL CHECK (week BETWEEN 1 AND 9),
    day     INTEGER NOT NULL CHECK (day BETWEEN 1 AND 3),
    name    TEXT    NOT NULL CHECK (length(trim(name)) > 0),
    summary TEXT    NOT NULL DEFAULT '',
    UNIQUE (week, day)
);

-- Intervals of a session, in execution order. Re-written by the seed on
-- every start, so editing internal/store/plan.go is enough to change the plan.
CREATE TABLE stage_cycles (
    stage_id INTEGER NOT NULL REFERENCES stages (id) ON DELETE CASCADE,
    position INTEGER NOT NULL CHECK (position > 0),
    type     TEXT    NOT NULL CHECK (type IN ('warmup', 'walk', 'run', 'cooldown')),
    duration INTEGER NOT NULL CHECK (duration > 0), -- seconds
    PRIMARY KEY (stage_id, position)
);

-- Every finished or abandoned workout.
CREATE TABLE runs (
    id                INTEGER PRIMARY KEY,
    stage_id          INTEGER NOT NULL REFERENCES stages (id),
    status            TEXT    NOT NULL CHECK (status IN ('completed', 'canceled')),
    completed_seconds INTEGER NOT NULL CHECK (completed_seconds >= 0), -- plan seconds done
    elapsed_seconds   INTEGER NOT NULL CHECK (elapsed_seconds >= 0),   -- wall clock, pauses excluded
    progress          REAL    NOT NULL CHECK (progress BETWEEN 0 AND 1),
    is_repeat         INTEGER NOT NULL DEFAULT 0 CHECK (is_repeat IN (0, 1)),
    xp_earned         INTEGER NOT NULL CHECK (xp_earned >= 0),
    created_at        TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE INDEX runs_stage_status ON runs (stage_id, status);
CREATE INDEX runs_created      ON runs (created_at DESC, id DESC);
