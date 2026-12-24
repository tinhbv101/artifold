CREATE TABLE access_requests (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    page_id      TEXT NOT NULL,
    user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    note         TEXT NOT NULL,
    state        TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'granted', 'refused', 'closed')),
    created_at   INTEGER NOT NULL,
    asked_at     INTEGER NOT NULL,
    closed_at    INTEGER,
    told_user_id INTEGER
);
CREATE UNIQUE INDEX access_requests_open ON access_requests(page_id, user_id) WHERE state = 'open';
CREATE INDEX access_requests_user ON access_requests(user_id, created_at);
