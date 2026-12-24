CREATE TABLE page_freshness (
    page_id    TEXT PRIMARY KEY REFERENCES pages(id) ON DELETE CASCADE,
    person_id  INTEGER NOT NULL REFERENCES users(id),
    months     INTEGER NOT NULL DEFAULT 0,
    due_day    TEXT NOT NULL,
    told_day   TEXT NOT NULL DEFAULT '',
    told_id    INTEGER NOT NULL DEFAULT 0,
    checked_by INTEGER REFERENCES users(id),
    checked_at INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX page_freshness_due ON page_freshness(due_day) WHERE due_day <> '';
