CREATE TABLE automations (
    id           INTEGER PRIMARY KEY,
    owner_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    page_id      TEXT REFERENCES pages(id) ON DELETE CASCADE,
    workspace_id INTEGER REFERENCES workspaces(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    rule         TEXT NOT NULL,
    trigger_type TEXT NOT NULL,
    enabled      INTEGER NOT NULL DEFAULT 1,
    paused       TEXT NOT NULL DEFAULT '',
    last_tick    INTEGER NOT NULL DEFAULT 0,
    created_at   INTEGER NOT NULL,
    CHECK ((page_id IS NULL) <> (workspace_id IS NULL))
);
CREATE INDEX automations_owner ON automations(owner_id);
CREATE INDEX automations_page ON automations(page_id);
CREATE INDEX automations_workspace ON automations(workspace_id);

CREATE TABLE automation_runs (
    id      INTEGER PRIMARY KEY,
    rule_id INTEGER NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
    at      INTEGER NOT NULL,
    cause   TEXT NOT NULL,
    status  TEXT NOT NULL CHECK (status IN ('ok', 'error', 'capped', 'paused')),
    error   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX automation_runs_rule ON automation_runs(rule_id, at);

CREATE TABLE forge_tokens (
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider   TEXT NOT NULL CHECK (provider IN ('github', 'gitlab')),
    base_url   TEXT NOT NULL,
    token      BLOB NOT NULL,
    hint       TEXT NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, provider)
);

CREATE TABLE forge_status (
    page_id    TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    url        TEXT NOT NULL,
    state      TEXT NOT NULL,
    ci         TEXT NOT NULL,
    approvals  INTEGER NOT NULL,
    title      TEXT NOT NULL,
    error      TEXT NOT NULL,
    fetched_at INTEGER NOT NULL,
    PRIMARY KEY (page_id, user_id, url)
);

CREATE TABLE forge_hooks (
    id         INTEGER PRIMARY KEY,
    page_id    TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    creator_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    secret     BLOB NOT NULL,
    column_id  TEXT NOT NULL,
    paused     TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX forge_hooks_page ON forge_hooks(page_id);
