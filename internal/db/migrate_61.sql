CREATE TABLE goals (
    id           TEXT PRIMARY KEY,
    workspace_id INTEGER REFERENCES workspaces(id) ON DELETE CASCADE,
    title        TEXT NOT NULL,
    note         TEXT NOT NULL DEFAULT '',
    quarter      TEXT NOT NULL,
    owner_id     INTEGER REFERENCES users(id) ON DELETE SET NULL,
    author_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at   INTEGER NOT NULL,
    reopened     INTEGER NOT NULL DEFAULT 0,
    version      INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX goals_quarter ON goals(quarter, created_at);
CREATE INDEX goals_workspace ON goals(workspace_id) WHERE workspace_id IS NOT NULL;
CREATE INDEX goals_owner ON goals(owner_id, quarter);
CREATE INDEX goals_author ON goals(author_id, quarter);
CREATE TABLE goal_results (
    id       TEXT PRIMARY KEY,
    goal_id  TEXT NOT NULL REFERENCES goals(id) ON DELETE CASCADE,
    pos      INTEGER NOT NULL DEFAULT 0,
    title    TEXT NOT NULL,
    unit     TEXT NOT NULL DEFAULT '',
    start    REAL NOT NULL,
    target   REAL NOT NULL,
    value    REAL,
    bound    INTEGER NOT NULL DEFAULT 0,
    page_id  TEXT REFERENCES pages(id) ON DELETE SET NULL,
    place    TEXT NOT NULL DEFAULT '',
    bound_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
    bound_to INTEGER NOT NULL DEFAULT 0,
    bind     TEXT NOT NULL DEFAULT '',
    state    TEXT NOT NULL DEFAULT '',
    read_at  INTEGER NOT NULL DEFAULT 0,
    tried_at INTEGER NOT NULL DEFAULT 0,
    job_at   INTEGER NOT NULL DEFAULT 0,
    kept     INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
CREATE INDEX goal_results_goal ON goal_results(goal_id, pos);
CREATE INDEX goal_results_page ON goal_results(page_id, id) WHERE page_id IS NOT NULL;
CREATE INDEX goal_results_binder ON goal_results(bound_by) WHERE bound_by IS NOT NULL;
CREATE TABLE goal_points (
    result_id TEXT NOT NULL REFERENCES goal_results(id) ON DELETE CASCADE,
    day       TEXT NOT NULL,
    value     REAL NOT NULL,
    PRIMARY KEY (result_id, day)
) WITHOUT ROWID;
CREATE TABLE goal_checkins (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    goal_id   TEXT NOT NULL REFERENCES goals(id) ON DELETE CASCADE,
    author_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
    status    TEXT NOT NULL,
    note      TEXT NOT NULL,
    at        INTEGER NOT NULL
);
CREATE INDEX goal_checkins_goal ON goal_checkins(goal_id, id);
CREATE INDEX goal_checkins_author ON goal_checkins(author_id) WHERE author_id IS NOT NULL;
CREATE TABLE goal_reminders (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    wanted  INTEGER NOT NULL,
    week    TEXT NOT NULL DEFAULT ''
);
CREATE VIEW goal_access AS
    SELECT g.id AS goal_id, u.id AS user_id FROM goals g JOIN users u
    WHERE u.id NOT IN (SELECT user_id FROM guest_users)
        AND (g.workspace_id IS NULL OR EXISTS (SELECT 1 FROM workspace_users w WHERE w.workspace_id = g.workspace_id AND w.user_id = u.id));
