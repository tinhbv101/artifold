CREATE TABLE form_files (
    id           TEXT PRIMARY KEY,
    form_id      TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    field_id     TEXT NOT NULL,
    uploader_id  INTEGER NOT NULL,
    visit        TEXT NOT NULL DEFAULT '',
    name         TEXT NOT NULL,
    size         INTEGER NOT NULL,
    content_type TEXT NOT NULL,
    created_at   INTEGER NOT NULL,
    claimed_at   INTEGER,
    checked_at   INTEGER,
    missed_at    INTEGER,
    request_id   INTEGER
);
CREATE INDEX form_files_form ON form_files(form_id, created_at);
CREATE INDEX form_files_unclaimed ON form_files(created_at) WHERE claimed_at IS NULL;
