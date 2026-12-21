CREATE TABLE team_templates (
    id           INTEGER PRIMARY KEY,
    name         TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    kind         TEXT NOT NULL DEFAULT '',
    workspace_id INTEGER REFERENCES workspaces(id) ON DELETE CASCADE,
    author_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
    placeholders TEXT NOT NULL DEFAULT '[]',
    content      BLOB NOT NULL,
    bytes        INTEGER NOT NULL,
    created_at   INTEGER NOT NULL
);
CREATE INDEX team_templates_workspace ON team_templates(workspace_id);
