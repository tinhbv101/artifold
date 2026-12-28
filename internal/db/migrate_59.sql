CREATE TABLE time_choices (
    id           TEXT PRIMARY KEY,
    workspace_id INTEGER REFERENCES workspaces(id) ON DELETE CASCADE,
    private      INTEGER NOT NULL DEFAULT 0,
    title        TEXT NOT NULL,
    place        TEXT NOT NULL DEFAULT '',
    note         TEXT NOT NULL DEFAULT '',
    author_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
    zone         TEXT NOT NULL,
    minutes      INTEGER NOT NULL,
    starts       TEXT NOT NULL,
    closes_at    INTEGER NOT NULL,
    remind_at    INTEGER,
    closed_at    INTEGER,
    chosen       INTEGER NOT NULL DEFAULT 0,
    event_id     TEXT REFERENCES team_events(id) ON DELETE SET NULL,
    created_at   INTEGER NOT NULL,
    decider_id   INTEGER REFERENCES users(id) ON DELETE SET NULL,
    author_left  INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
CREATE INDEX time_choices_author ON time_choices(author_id, created_at);
CREATE INDEX time_choices_decider ON time_choices(decider_id) WHERE decider_id IS NOT NULL;
CREATE INDEX time_choices_workspace ON time_choices(workspace_id) WHERE workspace_id IS NOT NULL;
CREATE INDEX time_choices_event ON time_choices(event_id) WHERE event_id IS NOT NULL;
CREATE INDEX time_choices_remind ON time_choices(remind_at) WHERE remind_at IS NOT NULL;
CREATE TABLE time_choice_people (
    choice_id TEXT NOT NULL REFERENCES time_choices(id) ON DELETE CASCADE,
    user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    answers   TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (choice_id, user_id)
) WITHOUT ROWID;
CREATE INDEX time_choice_people_user ON time_choice_people(user_id, choice_id);
CREATE VIEW time_choice_access AS
    SELECT c.id AS choice_id, u.id AS user_id FROM time_choices c JOIN users u
    WHERE u.id NOT IN (SELECT user_id FROM guest_users)
        AND (c.workspace_id IS NULL OR EXISTS (SELECT 1 FROM workspace_users w WHERE w.workspace_id = c.workspace_id AND w.user_id = u.id))
        AND (c.author_id = u.id OR EXISTS (SELECT 1 FROM time_choice_people p WHERE p.choice_id = c.id AND p.user_id = u.id));
CREATE TRIGGER time_choice_left_team AFTER DELETE ON allowed_emails BEGIN
    DELETE FROM time_choice_people WHERE user_id IN (SELECT id FROM users WHERE email = old.email);
    UPDATE time_choices SET author_left = 1 WHERE closed_at IS NULL AND author_id IN (SELECT id FROM users WHERE email = old.email);
END;
CREATE TRIGGER time_choice_left_workspace AFTER DELETE ON workspace_members BEGIN
    DELETE FROM time_choice_people WHERE choice_id IN (SELECT id FROM time_choices WHERE workspace_id = old.workspace_id)
        AND (old.user_id IS NULL OR user_id = old.user_id)
        AND user_id NOT IN (SELECT user_id FROM workspace_users WHERE workspace_id = old.workspace_id);
    UPDATE time_choices SET author_left = 1 WHERE closed_at IS NULL AND workspace_id = old.workspace_id AND (old.user_id IS NULL OR author_id = old.user_id)
        AND author_id NOT IN (SELECT user_id FROM workspace_users WHERE workspace_id = old.workspace_id);
END;
CREATE TRIGGER time_choice_left_group AFTER DELETE ON user_group_members BEGIN
    DELETE FROM time_choice_people WHERE user_id = old.user_id AND choice_id IN (
        SELECT c.id FROM time_choices c JOIN workspace_members m ON m.workspace_id = c.workspace_id WHERE m.group_id = old.group_id
            AND NOT EXISTS (SELECT 1 FROM workspace_users w WHERE w.workspace_id = c.workspace_id AND w.user_id = old.user_id));
    UPDATE time_choices SET author_left = 1 WHERE closed_at IS NULL AND author_id = old.user_id
        AND workspace_id IN (SELECT workspace_id FROM workspace_members WHERE group_id = old.group_id)
        AND NOT EXISTS (SELECT 1 FROM workspace_users w WHERE w.workspace_id = time_choices.workspace_id AND w.user_id = old.user_id);
END;
CREATE TRIGGER time_choice_author_gone AFTER UPDATE OF author_id ON time_choices WHEN new.author_id IS NULL AND new.closed_at IS NULL BEGIN
    UPDATE time_choices SET author_left = 1 WHERE id = new.id;
END;
CREATE TRIGGER time_choice_author_left AFTER UPDATE OF author_left ON time_choices WHEN new.author_left = 1 AND new.closed_at IS NULL BEGIN
    UPDATE time_choices SET closed_at = unixepoch(), remind_at = NULL WHERE id = new.id
        AND NOT EXISTS (SELECT 1 FROM time_choice_people p WHERE p.choice_id = new.id AND p.user_id = new.decider_id);
END;
CREATE TRIGGER time_choice_decider_left AFTER DELETE ON time_choice_people BEGIN
    UPDATE time_choices SET closed_at = unixepoch(), remind_at = NULL
        WHERE id = old.choice_id AND author_left = 1 AND closed_at IS NULL AND (decider_id IS NULL OR decider_id = old.user_id);
END;
