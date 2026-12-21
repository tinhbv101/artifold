CREATE TABLE webhooks_in (
    id         INTEGER PRIMARY KEY,
    owner_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    page_id    TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    target     TEXT NOT NULL CHECK (target IN ('sheet', 'tasks')),
    mapping    TEXT NOT NULL,
    paused     TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX webhooks_in_owner ON webhooks_in(owner_id);

CREATE TABLE webhooks_out (
    id           INTEGER PRIMARY KEY,
    owner_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    page_id      TEXT REFERENCES pages(id) ON DELETE CASCADE,
    workspace_id INTEGER REFERENCES workspaces(id) ON DELETE CASCADE,
    url          TEXT NOT NULL,
    events       TEXT NOT NULL,
    secret       BLOB NOT NULL,
    created_at   INTEGER NOT NULL,
    CHECK ((page_id IS NULL) <> (workspace_id IS NULL))
);
CREATE INDEX webhooks_out_owner ON webhooks_out(owner_id);
CREATE INDEX webhooks_out_page ON webhooks_out(page_id);
CREATE INDEX webhooks_out_workspace ON webhooks_out(workspace_id);

CREATE TABLE webhook_deliveries (
    id       INTEGER PRIMARY KEY,
    hook     TEXT NOT NULL CHECK (hook IN ('in', 'out')),
    hook_id  INTEGER NOT NULL,
    at       INTEGER NOT NULL,
    event    TEXT NOT NULL,
    status   INTEGER NOT NULL,
    ok       INTEGER NOT NULL,
    attempts INTEGER NOT NULL,
    detail   TEXT NOT NULL
);
CREATE INDEX webhook_deliveries_hook ON webhook_deliveries(hook, hook_id, id);

CREATE TABLE calendar_feeds (
    user_id       INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    token_hash    TEXT NOT NULL UNIQUE,
    pinned_boards INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL
);
