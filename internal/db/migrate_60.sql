CREATE TABLE time_log (
    id         TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    page_id    TEXT REFERENCES pages(id) ON DELETE SET NULL,
    card_id    TEXT NOT NULL,
    day        TEXT NOT NULL,
    hours      INTEGER NOT NULL CHECK (hours BETWEEN 25 AND 2400),
    note       TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    sealed     INTEGER NOT NULL DEFAULT 0 CHECK (sealed IN (0, 1))
) WITHOUT ROWID;
CREATE INDEX time_log_user ON time_log(user_id, day);
CREATE INDEX time_log_page ON time_log(page_id, sealed, day) WHERE page_id IS NOT NULL;
CREATE INDEX time_log_card ON time_log(user_id, page_id, card_id);
CREATE TABLE time_clocks (
    user_id    INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    id         TEXT NOT NULL UNIQUE,
    page_id    TEXT REFERENCES pages(id) ON DELETE SET NULL,
    card_id    TEXT NOT NULL,
    started_at INTEGER NOT NULL,
    sealed     INTEGER NOT NULL DEFAULT 0 CHECK (sealed IN (0, 1))
);
CREATE INDEX time_clocks_page ON time_clocks(page_id) WHERE page_id IS NOT NULL;
