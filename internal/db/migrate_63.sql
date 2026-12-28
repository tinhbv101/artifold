CREATE TABLE doc_decisions (
    page_id     TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    block_id    TEXT NOT NULL,
    text        TEXT NOT NULL,
    folded      TEXT NOT NULL,
    who         INTEGER NOT NULL DEFAULT 0,
    day         TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL,
    newer_page  TEXT NOT NULL DEFAULT '',
    newer_block TEXT NOT NULL DEFAULT '',
    changed_at  INTEGER NOT NULL,
    gone_at     INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (page_id, block_id)
) WITHOUT ROWID;
CREATE INDEX doc_decisions_day ON doc_decisions(day) WHERE gone_at = 0;
CREATE INDEX doc_decisions_gone ON doc_decisions(gone_at) WHERE gone_at <> 0;
CREATE TABLE doc_decision_pages (
    page_id TEXT PRIMARY KEY REFERENCES pages(id) ON DELETE CASCADE,
    version INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
