CREATE TABLE digest_settings (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    freq    TEXT NOT NULL DEFAULT 'off' CHECK (freq IN ('off', 'daily', 'weekly')),
    period  TEXT NOT NULL DEFAULT '',
    sent_at INTEGER NOT NULL DEFAULT 0
);
