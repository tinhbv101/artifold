CREATE TABLE task_notices (
    page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    card_id TEXT NOT NULL,
    user_id INTEGER NOT NULL,
    what    TEXT NOT NULL,
    PRIMARY KEY (page_id, card_id, user_id, what)
) WITHOUT ROWID;
