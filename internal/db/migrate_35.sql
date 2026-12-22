CREATE TABLE attachments (
    id           INTEGER PRIMARY KEY,
    page_id      TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    uploader_id  INTEGER NOT NULL,
    name         TEXT NOT NULL,
    size         INTEGER NOT NULL,
    content_type TEXT NOT NULL,
    created_at   INTEGER NOT NULL
);
CREATE INDEX attachments_page ON attachments(page_id, id);

CREATE TABLE attachment_comments (
    id            INTEGER PRIMARY KEY,
    attachment_id INTEGER NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
    parent_id     INTEGER REFERENCES attachment_comments(id) ON DELETE CASCADE,
    user_id       INTEGER NOT NULL,
    page_no       INTEGER NOT NULL DEFAULT 1,
    x REAL NOT NULL DEFAULT 0,
    y REAL NOT NULL DEFAULT 0,
    w REAL NOT NULL DEFAULT 0,
    h REAL NOT NULL DEFAULT 0,
    body          TEXT NOT NULL,
    created_at    INTEGER NOT NULL
);
CREATE INDEX attachment_comments_att ON attachment_comments(attachment_id, id);

ALTER TABLE pages ADD COLUMN attachments_public INTEGER NOT NULL DEFAULT 0;
