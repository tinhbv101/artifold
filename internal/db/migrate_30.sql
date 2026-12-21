CREATE TABLE app_settings (
    key   TEXT PRIMARY KEY,
    value INTEGER NOT NULL
);

CREATE TABLE user_quotas (
    user_id   INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    max_bytes INTEGER NOT NULL CHECK (max_bytes > 0)
);

CREATE TABLE workspace_retention (
    workspace_id INTEGER PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    days         INTEGER NOT NULL CHECK (days > 0),
    grace_days   INTEGER NOT NULL CHECK (grace_days > 0)
);

CREATE TABLE retention_warnings (
    page_id   TEXT PRIMARY KEY REFERENCES pages(id) ON DELETE CASCADE,
    warned_at INTEGER NOT NULL
);

ALTER TABLE api_keys ADD COLUMN scope TEXT NOT NULL DEFAULT '';
