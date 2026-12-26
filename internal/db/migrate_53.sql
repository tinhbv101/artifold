CREATE TABLE doc_tasks (
    page_id    TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    block_id   TEXT NOT NULL,
    text       TEXT NOT NULL,
    who        INTEGER NOT NULL DEFAULT 0,
    last_who   INTEGER NOT NULL DEFAULT 0,
    due        TEXT NOT NULL DEFAULT '',
    done       INTEGER NOT NULL DEFAULT 0,
    changed_at INTEGER NOT NULL,
    gone_at    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (page_id, block_id)
) WITHOUT ROWID;
CREATE INDEX doc_tasks_who ON doc_tasks(who, due) WHERE gone_at = 0 AND who <> 0;
CREATE INDEX doc_tasks_due ON doc_tasks(due) WHERE gone_at = 0 AND due <> '';
CREATE INDEX doc_tasks_gone ON doc_tasks(gone_at) WHERE gone_at <> 0;
CREATE TABLE doc_task_pages (
    page_id TEXT PRIMARY KEY REFERENCES pages(id) ON DELETE CASCADE
) WITHOUT ROWID;
