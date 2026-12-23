CREATE TABLE live_op_ids (
    page_id    TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    op_id      TEXT NOT NULL,
    seq        INTEGER NOT NULL,
    applied_at INTEGER NOT NULL,
    PRIMARY KEY (page_id, user_id, op_id)
) WITHOUT ROWID;

CREATE INDEX live_op_ids_applied ON live_op_ids(applied_at);

CREATE TABLE live_moves (
    page_id  TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    seq      INTEGER NOT NULL,
    n        INTEGER NOT NULL,
    op       TEXT NOT NULL,
    coll     TEXT NOT NULL,
    id       TEXT NOT NULL,
    dest     TEXT NOT NULL,
    client   TEXT NOT NULL,
    num      INTEGER NOT NULL,
    rest     TEXT NOT NULL,
    named    TEXT NOT NULL,
    made     INTEGER NOT NULL,
    done     INTEGER NOT NULL,
    head     TEXT,
    tail     TEXT,
    moved_at INTEGER NOT NULL,
    PRIMARY KEY (page_id, seq, n)
) WITHOUT ROWID;

CREATE INDEX live_moves_moved ON live_moves(moved_at);
CREATE INDEX live_moves_text ON live_moves(page_id, seq, n) WHERE head IS NOT NULL;
