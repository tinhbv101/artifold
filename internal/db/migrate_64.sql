CREATE TABLE paths (
    id           TEXT PRIMARY KEY,
    workspace_id INTEGER REFERENCES workspaces(id) ON DELETE CASCADE,
    title        TEXT NOT NULL,
    note         TEXT NOT NULL DEFAULT '',
    author_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at   INTEGER NOT NULL,
    version      INTEGER NOT NULL DEFAULT 1
) WITHOUT ROWID;
CREATE INDEX paths_author ON paths(author_id) WHERE author_id IS NOT NULL;
CREATE INDEX paths_workspace ON paths(workspace_id) WHERE workspace_id IS NOT NULL;
CREATE TABLE path_steps (
    id      TEXT PRIMARY KEY,
    path_id TEXT NOT NULL REFERENCES paths(id) ON DELETE CASCADE,
    pos     INTEGER NOT NULL,
    page_id TEXT REFERENCES pages(id) ON DELETE SET NULL,
    note    TEXT NOT NULL DEFAULT '',
    quiz    INTEGER NOT NULL DEFAULT 0,
    since   INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
CREATE UNIQUE INDEX path_steps_once ON path_steps(path_id, page_id) WHERE page_id IS NOT NULL;
CREATE INDEX path_steps_path ON path_steps(path_id, pos);
CREATE INDEX path_steps_page ON path_steps(page_id) WHERE page_id IS NOT NULL;
CREATE TABLE path_leads (
    path_id TEXT NOT NULL REFERENCES paths(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    since   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (path_id, user_id)
) WITHOUT ROWID;
CREATE INDEX path_leads_user ON path_leads(user_id);
CREATE TABLE path_people (
    path_id   TEXT NOT NULL REFERENCES paths(id) ON DELETE CASCADE,
    user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    due       TEXT NOT NULL DEFAULT '',
    remind_at INTEGER,
    since     INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (path_id, user_id)
) WITHOUT ROWID;
CREATE INDEX path_people_user ON path_people(user_id);
CREATE INDEX path_people_remind ON path_people(remind_at) WHERE remind_at IS NOT NULL;
CREATE TABLE path_reasons (
    path_id  TEXT NOT NULL,
    user_id  INTEGER NOT NULL,
    group_id INTEGER NOT NULL,
    PRIMARY KEY (path_id, user_id, group_id),
    FOREIGN KEY (path_id, user_id) REFERENCES path_people(path_id, user_id) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE INDEX path_reasons_user ON path_reasons(user_id, group_id);
CREATE TABLE path_ticks (
    step_id TEXT NOT NULL REFERENCES path_steps(id) ON DELETE CASCADE,
    path_id TEXT NOT NULL,
    user_id INTEGER NOT NULL,
    at      INTEGER NOT NULL,
    PRIMARY KEY (step_id, user_id),
    FOREIGN KEY (path_id, user_id) REFERENCES path_people(path_id, user_id) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE INDEX path_ticks_person ON path_ticks(path_id, user_id);
CREATE TABLE path_shown (
    step_id TEXT NOT NULL REFERENCES path_steps(id) ON DELETE CASCADE,
    path_id TEXT NOT NULL,
    user_id INTEGER NOT NULL,
    at      INTEGER NOT NULL,
    PRIMARY KEY (step_id, user_id),
    FOREIGN KEY (path_id, user_id) REFERENCES path_people(path_id, user_id) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE INDEX path_shown_person ON path_shown(path_id, user_id);
CREATE TRIGGER path_shown_other AFTER UPDATE OF quiz ON path_steps WHEN old.quiz <> new.quiz BEGIN
    DELETE FROM path_shown WHERE step_id = new.id;
END;
CREATE TABLE path_sent (
    path_id TEXT NOT NULL,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    by_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    at      INTEGER NOT NULL
);
CREATE INDEX path_sent_by ON path_sent(by_id, at);
CREATE INDEX path_sent_user ON path_sent(user_id);
CREATE INDEX path_sent_at ON path_sent(at);
CREATE VIEW path_access AS
    SELECT p.id AS path_id, u.id AS user_id FROM paths p JOIN users u
    WHERE u.id NOT IN (SELECT user_id FROM guest_users)
        AND (p.workspace_id IS NULL OR EXISTS (SELECT 1 FROM workspace_users w WHERE w.workspace_id = p.workspace_id AND w.user_id = u.id));
CREATE TRIGGER path_no_reason AFTER DELETE ON path_reasons BEGIN
    DELETE FROM path_people WHERE path_id = old.path_id AND user_id = old.user_id
        AND NOT EXISTS (SELECT 1 FROM path_reasons r WHERE r.path_id = old.path_id AND r.user_id = old.user_id);
END;
CREATE TRIGGER path_off AFTER DELETE ON path_people BEGIN
    UPDATE notifications SET read_at = unixepoch() WHERE user_id = old.user_id AND read_at IS NULL
        AND CASE WHEN kind = 'event' AND ref ->> '$.w' IN ('path_soon', 'paths_soon') THEN NOT EXISTS (SELECT 1 FROM path_people x
            WHERE x.user_id = old.user_id AND x.due <> '' AND (x.path_id = ref ->> '$.e' OR x.path_id IN (SELECT value FROM json_each(ref, '$.o'))))
            WHEN kind = 'event' THEN ref ->> '$.e' = old.path_id END;
END;
CREATE TRIGGER path_no_day AFTER UPDATE OF due ON path_people WHEN new.due = '' AND old.due <> '' BEGIN
    UPDATE notifications SET read_at = unixepoch() WHERE user_id = old.user_id AND read_at IS NULL
        AND CASE WHEN kind = 'event' AND ref ->> '$.w' IN ('path_soon', 'paths_soon') THEN NOT EXISTS (SELECT 1 FROM path_people x
            WHERE x.user_id = old.user_id AND x.due <> '' AND (x.path_id = ref ->> '$.e' OR x.path_id IN (SELECT value FROM json_each(ref, '$.o')))) END;
END;
CREATE TRIGGER path_group_gone BEFORE DELETE ON user_groups BEGIN
    INSERT INTO path_reasons(path_id, user_id, group_id) SELECT path_id, user_id, 0 FROM path_reasons WHERE group_id = old.id ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER path_left_team AFTER DELETE ON allowed_emails BEGIN
    DELETE FROM path_people WHERE user_id IN (SELECT id FROM users WHERE email = old.email);
    DELETE FROM path_leads WHERE user_id IN (SELECT id FROM users WHERE email = old.email);
    UPDATE paths SET author_id = NULL WHERE author_id IN (SELECT id FROM users WHERE email = old.email);
END;
CREATE TRIGGER path_left_workspace AFTER DELETE ON workspace_members BEGIN
    DELETE FROM path_people WHERE path_id IN (SELECT id FROM paths WHERE workspace_id = old.workspace_id)
        AND (old.user_id IS NULL OR user_id = old.user_id)
        AND user_id NOT IN (SELECT user_id FROM workspace_users WHERE workspace_id = old.workspace_id);
    DELETE FROM path_leads WHERE path_id IN (SELECT id FROM paths WHERE workspace_id = old.workspace_id)
        AND (old.user_id IS NULL OR user_id = old.user_id)
        AND user_id NOT IN (SELECT user_id FROM workspace_users WHERE workspace_id = old.workspace_id);
    UPDATE paths SET author_id = NULL WHERE workspace_id = old.workspace_id AND (old.user_id IS NULL OR author_id = old.user_id)
        AND author_id NOT IN (SELECT user_id FROM workspace_users WHERE workspace_id = old.workspace_id);
END;
CREATE TRIGGER path_left_group AFTER DELETE ON user_group_members BEGIN
    DELETE FROM path_reasons WHERE user_id = old.user_id AND group_id = old.group_id;
    DELETE FROM path_people WHERE user_id = old.user_id AND path_id IN (
        SELECT p.id FROM paths p JOIN workspace_members m ON m.workspace_id = p.workspace_id WHERE m.group_id = old.group_id
            AND NOT EXISTS (SELECT 1 FROM workspace_users w WHERE w.workspace_id = p.workspace_id AND w.user_id = old.user_id));
    DELETE FROM path_leads WHERE user_id = old.user_id AND path_id IN (
        SELECT p.id FROM paths p JOIN workspace_members m ON m.workspace_id = p.workspace_id WHERE m.group_id = old.group_id
            AND NOT EXISTS (SELECT 1 FROM workspace_users w WHERE w.workspace_id = p.workspace_id AND w.user_id = old.user_id));
    UPDATE paths SET author_id = NULL WHERE author_id = old.user_id
        AND workspace_id IN (SELECT workspace_id FROM workspace_members WHERE group_id = old.group_id)
        AND NOT EXISTS (SELECT 1 FROM workspace_users w WHERE w.workspace_id = paths.workspace_id AND w.user_id = old.user_id);
END;
