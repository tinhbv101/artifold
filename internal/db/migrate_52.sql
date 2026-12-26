CREATE TABLE reminders (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    page_id    TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    ref        TEXT NOT NULL DEFAULT '',
    note       TEXT NOT NULL DEFAULT '',
    due_at     INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX reminders_due_at ON reminders(due_at);
CREATE INDEX reminders_user_id ON reminders(user_id, due_at);
CREATE INDEX reminders_page_id ON reminders(page_id);
