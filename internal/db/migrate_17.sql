CREATE TABLE ai_keys (
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider   TEXT NOT NULL,
    sealed     BLOB NOT NULL,
    hint       TEXT NOT NULL,
    model      TEXT NOT NULL DEFAULT '',
    base_url   TEXT NOT NULL DEFAULT '',
    is_default INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, provider)
);

ALTER TABLE page_comments ADD COLUMN bot_name TEXT NOT NULL DEFAULT '';
