-- 0005_shop: the runners' shop, plus a small key/value settings table.
--
-- The shop works like in the original app: a player lists a reward for
-- another player ("PIZZA NIGHT" for 800 XP) and that player buys it with XP.
-- users.xp stays the lifetime total (ranking, trophies); the wallet balance
-- is users.xp minus the price of everything the player has bought.

CREATE TABLE offers (
    id           INTEGER PRIMARY KEY,
    creator_id   INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    recipient_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    title        TEXT    NOT NULL CHECK (length(trim(title)) BETWEEN 1 AND 60),
    price        INTEGER NOT NULL CHECK (price BETWEEN 1 AND 99999),
    created_at   TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    purchased_at TEXT, -- NULL while it is for sale
    CHECK (creator_id <> recipient_id)
);

CREATE INDEX offers_recipient ON offers (recipient_id, purchased_at);
CREATE INDEX offers_creator   ON offers (creator_id);

-- Instance settings (for now only the first-run setup code, kept across
-- restarts until setup is done).
CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
