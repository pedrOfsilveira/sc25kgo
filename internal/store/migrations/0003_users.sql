-- 0003_users: multiple profiles with passwords and login sessions.
--
-- The single `profile` row becomes user 1 (an admin with no password yet), and
-- every existing run is assigned to it. The first visit after upgrading shows
-- the setup screen, where that user picks a name and password, so no history
-- is lost.

CREATE TABLE users (
    id                INTEGER PRIMARY KEY,
    name              TEXT    NOT NULL UNIQUE COLLATE NOCASE
                      CHECK (length(trim(name)) BETWEEN 1 AND 24),
    password_hash     TEXT    NOT NULL DEFAULT '', -- '' = must set one at setup
    is_admin          INTEGER NOT NULL DEFAULT 0 CHECK (is_admin IN (0, 1)),
    xp                INTEGER NOT NULL DEFAULT 0 CHECK (xp >= 0),
    sound_enabled     INTEGER NOT NULL DEFAULT 1 CHECK (sound_enabled IN (0, 1)),
    vibration_enabled INTEGER NOT NULL DEFAULT 1 CHECK (vibration_enabled IN (0, 1)),
    created_at        TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

INSERT INTO users (id, name, is_admin, xp, sound_enabled, vibration_enabled, created_at)
SELECT id, name, 1, xp, sound_enabled, vibration_enabled, created_at FROM profile;

DROP TABLE profile;

-- SQLite cannot add a foreign-key column with a default, so rebuild runs.
CREATE TABLE runs_new (
    id                INTEGER PRIMARY KEY,
    user_id           INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    stage_id          INTEGER NOT NULL REFERENCES stages (id),
    status            TEXT    NOT NULL CHECK (status IN ('completed', 'canceled')),
    completed_seconds INTEGER NOT NULL CHECK (completed_seconds >= 0),
    elapsed_seconds   INTEGER NOT NULL CHECK (elapsed_seconds >= 0),
    progress          REAL    NOT NULL CHECK (progress BETWEEN 0 AND 1),
    is_repeat         INTEGER NOT NULL DEFAULT 0 CHECK (is_repeat IN (0, 1)),
    xp_earned         INTEGER NOT NULL CHECK (xp_earned >= 0),
    created_at        TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    photo             TEXT    NOT NULL DEFAULT ''
);

INSERT INTO runs_new (id, user_id, stage_id, status, completed_seconds, elapsed_seconds,
                      progress, is_repeat, xp_earned, created_at, photo)
SELECT id, 1, stage_id, status, completed_seconds, elapsed_seconds,
       progress, is_repeat, xp_earned, created_at, photo
FROM runs;

DROP TABLE runs;
ALTER TABLE runs_new RENAME TO runs;

CREATE INDEX runs_user_stage_status ON runs (user_id, stage_id, status);
CREATE INDEX runs_user_created      ON runs (user_id, created_at DESC, id DESC);

-- Login sessions. Only a SHA-256 of the cookie token is stored, so a leaked
-- database cannot be used to log in.
CREATE TABLE sessions (
    token_hash TEXT    PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    expires_at TEXT    NOT NULL
);

CREATE INDEX sessions_user ON sessions (user_id);
