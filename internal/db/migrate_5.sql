-- v5: live (realtime) data per page; live_kind is derived from the current version's index.html.
ALTER TABLE pages ADD COLUMN live_kind TEXT NOT NULL DEFAULT '';

CREATE TABLE live_stores (
    page_id TEXT PRIMARY KEY REFERENCES pages(id) ON DELETE CASCADE,
    seq     INTEGER NOT NULL,
    bytes   INTEGER NOT NULL,
    records INTEGER NOT NULL,
    -- highest seq whose tombstones were purged; Since below it cannot be replayed
    purged_seq INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE live_records (
    page_id    TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    coll       TEXT NOT NULL,
    id         TEXT NOT NULL,
    data       TEXT,
    seq        INTEGER NOT NULL,
    updated_by INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    deleted    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (page_id, coll, id)
);

CREATE INDEX live_records_seq ON live_records(page_id, seq);
