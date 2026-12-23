CREATE TABLE form_flows (
    form_id    TEXT PRIMARY KEY REFERENCES pages(id) ON DELETE CASCADE,
    allow_self INTEGER NOT NULL DEFAULT 0,
    steps      TEXT NOT NULL
);

CREATE TABLE form_requests (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    form_id      TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    title        TEXT NOT NULL,
    submitter_id INTEGER NOT NULL,
    answers      TEXT NOT NULL,
    status       TEXT NOT NULL,
    step         INTEGER NOT NULL,
    created_at   INTEGER NOT NULL,
    closed_at    INTEGER,
    told_step    INTEGER NOT NULL DEFAULT 0,
    rev          INTEGER NOT NULL DEFAULT 1,
    sheet_row    TEXT NOT NULL DEFAULT '',
    mirror_at    INTEGER
);
CREATE INDEX form_requests_form ON form_requests(form_id, status);
CREATE INDEX form_requests_submitter ON form_requests(submitter_id, id);
CREATE INDEX form_requests_mirror ON form_requests(mirror_at) WHERE mirror_at IS NOT NULL;

CREATE TABLE form_request_steps (
    request_id INTEGER NOT NULL REFERENCES form_requests(id) ON DELETE CASCADE,
    step       INTEGER NOT NULL,
    name       TEXT NOT NULL,
    mode       TEXT NOT NULL,
    allow_self INTEGER NOT NULL,
    PRIMARY KEY (request_id, step)
) WITHOUT ROWID;

CREATE TABLE form_request_approvers (
    request_id INTEGER NOT NULL,
    step       INTEGER NOT NULL,
    user_id    INTEGER NOT NULL,
    decision   TEXT NOT NULL DEFAULT 'pending',
    note       TEXT NOT NULL DEFAULT '',
    decided_at INTEGER,
    PRIMARY KEY (request_id, step, user_id),
    FOREIGN KEY (request_id, step) REFERENCES form_request_steps(request_id, step) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE INDEX form_request_approvers_user ON form_request_approvers(user_id, decision);
