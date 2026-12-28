CREATE TABLE form_quizzes (
    form_id    TEXT PRIMARY KEY REFERENCES pages(id) ON DELETE CASCADE,
    is_on      INTEGER NOT NULL DEFAULT 1,
    pass       INTEGER NOT NULL,
    tries      INTEGER NOT NULL DEFAULT 0,
    reveal     TEXT NOT NULL,
    answers    TEXT NOT NULL,
    rev        INTEGER NOT NULL DEFAULT 1,
    stale_told INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;

CREATE TABLE form_quiz_results (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    form_id    TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    user_id    INTEGER REFERENCES users(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    given      TEXT NOT NULL,
    marks      TEXT NOT NULL,
    status     TEXT NOT NULL,
    score      INTEGER NOT NULL,
    max        INTEGER NOT NULL,
    key_rev    INTEGER NOT NULL,
    rev        INTEGER NOT NULL DEFAULT 1,
    sent       TEXT NOT NULL DEFAULT '',
    sheet_row  TEXT NOT NULL DEFAULT '',
    mirror_at  INTEGER,
    sent_id    TEXT NOT NULL DEFAULT '',
    sent_sum   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX form_quiz_results_form ON form_quiz_results(form_id, status, id);
CREATE INDEX form_quiz_results_person ON form_quiz_results(user_id, form_id, id);
CREATE UNIQUE INDEX form_quiz_results_sent ON form_quiz_results(form_id, coalesce(user_id, 0), sent_id) WHERE sent_id <> '';
CREATE INDEX form_quiz_results_mirror ON form_quiz_results(mirror_at) WHERE mirror_at IS NOT NULL;
