CREATE TABLE user_groups (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    created_at INTEGER NOT NULL
);

CREATE TABLE user_group_members (
    group_id INTEGER NOT NULL REFERENCES user_groups(id) ON DELETE CASCADE,
    user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (group_id, user_id)
);
CREATE INDEX user_group_members_user ON user_group_members(user_id);

CREATE TABLE page_group_shares (
    page_id  TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    group_id INTEGER NOT NULL REFERENCES user_groups(id) ON DELETE CASCADE,
    role     TEXT NOT NULL CHECK (role IN ('view', 'edit')),
    PRIMARY KEY (page_id, group_id)
);
CREATE INDEX page_group_shares_group ON page_group_shares(group_id);

CREATE TABLE workspaces (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    created_at INTEGER NOT NULL
);

CREATE TABLE workspace_members (
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id      INTEGER REFERENCES users(id) ON DELETE CASCADE,
    group_id     INTEGER REFERENCES user_groups(id) ON DELETE CASCADE,
    CHECK ((user_id IS NULL) <> (group_id IS NULL)),
    UNIQUE (workspace_id, user_id),
    UNIQUE (workspace_id, group_id)
);

ALTER TABLE pages ADD COLUMN workspace_id INTEGER REFERENCES workspaces(id) ON DELETE RESTRICT;
CREATE INDEX pages_workspace_id ON pages(workspace_id);
ALTER TABLE folders ADD COLUMN workspace_id INTEGER REFERENCES workspaces(id) ON DELETE CASCADE;
ALTER TABLE team_channels ADD COLUMN workspace_id INTEGER REFERENCES workspaces(id) ON DELETE CASCADE;

CREATE VIEW workspace_users AS
    SELECT workspace_id, user_id FROM workspace_members WHERE user_id IS NOT NULL
    UNION
    SELECT w.workspace_id, m.user_id FROM workspace_members w JOIN user_group_members m ON m.group_id = w.group_id;

CREATE VIEW page_access AS
    SELECT p.id AS page_id, p.owner_id AS user_id, 3 AS rank, 'owner' AS via FROM pages p
    UNION ALL
    SELECT s.page_id, u.id, CASE s.role WHEN 'edit' THEN 2 ELSE 1 END, 'share'
        FROM page_shares s JOIN users u ON u.email = s.email
    UNION ALL
    SELECT g.page_id, m.user_id, CASE g.role WHEN 'edit' THEN 2 ELSE 1 END, 'share'
        FROM page_group_shares g JOIN user_group_members m ON m.group_id = g.group_id
    UNION ALL
    SELECT p.id, u.id, CASE p.team_access WHEN 'edit' THEN 2 ELSE 1 END, 'team'
        FROM pages p JOIN users u WHERE p.team_access IS NOT NULL AND p.workspace_id IS NULL
    UNION ALL
    SELECT p.id, w.user_id, CASE p.team_access WHEN 'edit' THEN 2 ELSE 1 END, 'team'
        FROM pages p JOIN workspace_users w ON w.workspace_id = p.workspace_id WHERE p.team_access IS NOT NULL;
