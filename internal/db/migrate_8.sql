CREATE TABLE live_snapshots (
    id          INTEGER PRIMARY KEY,
    page_id     TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL,
    seq         INTEGER NOT NULL,
    author_id   INTEGER NOT NULL,
    author_name TEXT NOT NULL DEFAULT '',
    reason      TEXT NOT NULL CHECK (reason IN ('auto', 'batch', 'checkpoint', 'restore')),
    records     INTEGER NOT NULL,
    bytes       INTEGER NOT NULL,
    data        BLOB NOT NULL,
    created_at  INTEGER NOT NULL
);
CREATE INDEX live_snapshots_page ON live_snapshots(page_id, created_at);
