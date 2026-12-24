CREATE TABLE read_rounds (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    page_id      TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    round        INTEGER NOT NULL,
    asker_id     INTEGER NOT NULL REFERENCES users(id),
    version      INTEGER NOT NULL,
    seq          INTEGER NOT NULL,
    due_day      TEXT NOT NULL DEFAULT '',
    left_out     INTEGER NOT NULL DEFAULT 0,
    reminded_day TEXT NOT NULL DEFAULT '',
    changed_at   INTEGER NOT NULL DEFAULT 0,
    created_at   INTEGER NOT NULL,
    UNIQUE (page_id, round)
);

CREATE INDEX read_rounds_due ON read_rounds(due_day) WHERE due_day <> '';

CREATE TABLE read_recipients (
    round_id     INTEGER NOT NULL REFERENCES read_rounds(id) ON DELETE CASCADE,
    user_id      INTEGER NOT NULL REFERENCES users(id),
    confirmed_at INTEGER,
    PRIMARY KEY (round_id, user_id)
) WITHOUT ROWID;

CREATE INDEX read_recipients_waiting ON read_recipients(user_id) WHERE confirmed_at IS NULL;
