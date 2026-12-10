-- 0004_run_client_id: make saving a run idempotent.
--
-- The phone gives every finished workout a random id before sending it. If
-- the answer is lost (signal drops right after the server saved the run) the
-- phone sends it again, and the id lets the server return the run it already
-- has instead of recording it, and its XP, twice. Runs saved before this
-- migration have no id (NULL), which the partial index ignores.
ALTER TABLE runs ADD COLUMN client_id TEXT;

CREATE UNIQUE INDEX runs_user_client_id ON runs (user_id, client_id) WHERE client_id IS NOT NULL;
