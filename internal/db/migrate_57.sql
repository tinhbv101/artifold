CREATE TABLE team_events (
    id           TEXT PRIMARY KEY,
    workspace_id INTEGER REFERENCES workspaces(id) ON DELETE CASCADE,
    private      INTEGER NOT NULL DEFAULT 0,
    title        TEXT NOT NULL,
    place        TEXT NOT NULL DEFAULT '',
    note         TEXT NOT NULL DEFAULT '',
    page_id      TEXT REFERENCES pages(id) ON DELETE SET NULL,
    author_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
    all_day      INTEGER NOT NULL DEFAULT 0,
    zone         TEXT NOT NULL,
    start_at     INTEGER NOT NULL,
    end_at       INTEGER NOT NULL,
    clock        INTEGER NOT NULL DEFAULT 0,
    close        INTEGER NOT NULL DEFAULT 0,
    repeat       TEXT NOT NULL DEFAULT '',
    weekdays     INTEGER NOT NULL DEFAULT 0,
    month_day    INTEGER NOT NULL DEFAULT 0,
    until_day    TEXT NOT NULL DEFAULT '',
    times        INTEGER NOT NULL DEFAULT 0,
    last_day     TEXT NOT NULL,
    seen_from    INTEGER NOT NULL,
    seen_to      INTEGER NOT NULL,
    remind       INTEGER NOT NULL DEFAULT 0,
    remind_at    INTEGER,
    updated_at   INTEGER NOT NULL,
    version      INTEGER NOT NULL DEFAULT 1
) WITHOUT ROWID;
CREATE INDEX team_events_seen ON team_events(seen_to, seen_from);
CREATE INDEX team_events_remind ON team_events(remind_at) WHERE remind_at IS NOT NULL;
CREATE INDEX team_events_workspace ON team_events(workspace_id) WHERE workspace_id IS NOT NULL;
CREATE INDEX team_events_page ON team_events(page_id) WHERE page_id IS NOT NULL;
CREATE INDEX team_events_author ON team_events(author_id, seen_to);
CREATE TABLE team_event_people (
    event_id TEXT NOT NULL REFERENCES team_events(id) ON DELETE CASCADE,
    user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    answer   TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (event_id, user_id)
) WITHOUT ROWID;
CREATE INDEX team_event_people_user ON team_event_people(user_id, event_id);
CREATE TABLE team_event_changes (
    event_id TEXT NOT NULL REFERENCES team_events(id) ON DELETE CASCADE,
    day      TEXT NOT NULL,
    start_at INTEGER,
    end_at   INTEGER,
    PRIMARY KEY (event_id, day)
) WITHOUT ROWID;
CREATE VIEW team_event_access AS
    SELECT e.id AS event_id, u.id AS user_id FROM team_events e JOIN users u
    WHERE u.id NOT IN (SELECT user_id FROM guest_users)
        AND (e.workspace_id IS NULL OR EXISTS (SELECT 1 FROM workspace_users w WHERE w.workspace_id = e.workspace_id AND w.user_id = u.id))
        AND (e.private = 0 OR e.author_id = u.id OR EXISTS (SELECT 1 FROM team_event_people p WHERE p.event_id = e.id AND p.user_id = u.id));
CREATE TRIGGER team_event_left_team AFTER DELETE ON allowed_emails BEGIN
    DELETE FROM team_event_people WHERE user_id IN (SELECT id FROM users WHERE email = old.email);
END;
CREATE TRIGGER team_event_left_workspace AFTER DELETE ON workspace_members BEGIN
    DELETE FROM team_event_people WHERE event_id IN (SELECT id FROM team_events WHERE workspace_id = old.workspace_id)
        AND user_id NOT IN (SELECT user_id FROM workspace_users WHERE workspace_id = old.workspace_id);
END;
CREATE TRIGGER team_event_left_group AFTER DELETE ON user_group_members BEGIN
    DELETE FROM team_event_people WHERE user_id = old.user_id AND event_id IN (
        SELECT e.id FROM team_events e JOIN workspace_members m ON m.workspace_id = e.workspace_id WHERE m.group_id = old.group_id
            AND NOT EXISTS (SELECT 1 FROM workspace_users w WHERE w.workspace_id = e.workspace_id AND w.user_id = old.user_id));
END;
