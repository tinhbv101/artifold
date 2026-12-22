CREATE TABLE live_drafts (
    page_id    TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    base_seq   INTEGER NOT NULL,
    base       TEXT NOT NULL,
    records    TEXT NOT NULL,
    seq        INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    used_at    INTEGER NOT NULL,
    PRIMARY KEY (page_id, user_id)
);
CREATE INDEX live_drafts_used ON live_drafts(used_at);

CREATE TABLE live_snapshots_v34 (
    id          INTEGER PRIMARY KEY,
    page_id     TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL,
    seq         INTEGER NOT NULL,
    author_id   INTEGER NOT NULL,
    author_name TEXT NOT NULL DEFAULT '',
    reason      TEXT NOT NULL CHECK (reason IN ('auto', 'batch', 'checkpoint', 'restore', 'draft')),
    records     INTEGER NOT NULL,
    bytes       INTEGER NOT NULL,
    data        BLOB NOT NULL,
    created_at  INTEGER NOT NULL
);
INSERT INTO live_snapshots_v34 (id, page_id, kind, seq, author_id, author_name, reason, records, bytes, data, created_at)
    SELECT id, page_id, kind, seq, author_id, author_name, reason, records, bytes, data, created_at FROM live_snapshots;
DROP TABLE live_snapshots;
ALTER TABLE live_snapshots_v34 RENAME TO live_snapshots;
CREATE INDEX live_snapshots_page ON live_snapshots(page_id, created_at);
