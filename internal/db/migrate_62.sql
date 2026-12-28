CREATE TABLE daily_reports (
    id           TEXT PRIMARY KEY,
    workspace_id INTEGER REFERENCES workspaces(id) ON DELETE CASCADE,
    title        TEXT NOT NULL,
    author_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
    author_left  INTEGER NOT NULL DEFAULT 0,
    zone         TEXT NOT NULL,
    minute       INTEGER NOT NULL,
    weekdays     INTEGER NOT NULL,
    questions    TEXT NOT NULL,
    later        TEXT NOT NULL DEFAULT '',
    later_from   TEXT NOT NULL DEFAULT '',
    next_at      INTEGER,
    stopped_at   INTEGER,
    created_at   INTEGER NOT NULL,
    version      INTEGER NOT NULL DEFAULT 1
) WITHOUT ROWID;
CREATE INDEX daily_reports_author ON daily_reports(author_id, created_at);
CREATE INDEX daily_reports_workspace ON daily_reports(workspace_id) WHERE workspace_id IS NOT NULL;
CREATE INDEX daily_reports_next ON daily_reports(next_at, id) WHERE next_at IS NOT NULL;
CREATE TABLE daily_report_people (
    report_id TEXT NOT NULL REFERENCES daily_reports(id) ON DELETE CASCADE,
    user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    from_day  TEXT NOT NULL,
    PRIMARY KEY (report_id, user_id)
) WITHOUT ROWID;
CREATE INDEX daily_report_people_user ON daily_report_people(user_id, report_id);
CREATE TABLE daily_report_days (
    report_id TEXT NOT NULL REFERENCES daily_reports(id) ON DELETE CASCADE,
    day       TEXT NOT NULL,
    questions TEXT NOT NULL,
    ends_at   INTEGER NOT NULL,
    PRIMARY KEY (report_id, day)
) WITHOUT ROWID;
CREATE INDEX daily_report_days_day ON daily_report_days(day);
CREATE TABLE daily_report_answers (
    report_id TEXT NOT NULL,
    day       TEXT NOT NULL,
    user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    away      INTEGER NOT NULL DEFAULT 0,
    answers   TEXT NOT NULL DEFAULT '',
    version   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (report_id, day, user_id),
    FOREIGN KEY (report_id, day) REFERENCES daily_report_days(report_id, day) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE INDEX daily_report_answers_user ON daily_report_answers(user_id, report_id, day);
CREATE VIEW daily_report_access AS
    SELECT r.id AS report_id, u.id AS user_id, CASE WHEN r.author_id = u.id AND r.author_left = 0 THEN '' ELSE p.from_day END AS from_day
    FROM daily_reports r JOIN users u LEFT JOIN daily_report_people p ON p.report_id = r.id AND p.user_id = u.id
    WHERE u.id NOT IN (SELECT user_id FROM guest_users)
        AND (r.workspace_id IS NULL OR EXISTS (SELECT 1 FROM workspace_users w WHERE w.workspace_id = r.workspace_id AND w.user_id = u.id))
        AND (r.author_id = u.id AND r.author_left = 0 OR p.user_id IS NOT NULL);
CREATE TRIGGER daily_report_left_team AFTER DELETE ON allowed_emails BEGIN
    DELETE FROM daily_report_people WHERE user_id IN (SELECT id FROM users WHERE email = old.email);
    UPDATE daily_reports SET author_left = 1 WHERE author_id IN (SELECT id FROM users WHERE email = old.email);
END;
CREATE TRIGGER daily_report_left_workspace AFTER DELETE ON workspace_members BEGIN
    DELETE FROM daily_report_people WHERE report_id IN (SELECT id FROM daily_reports WHERE workspace_id = old.workspace_id)
        AND (old.user_id IS NULL OR user_id = old.user_id)
        AND user_id NOT IN (SELECT user_id FROM workspace_users WHERE workspace_id = old.workspace_id);
    UPDATE daily_reports SET author_left = 1 WHERE workspace_id = old.workspace_id AND (old.user_id IS NULL OR author_id = old.user_id)
        AND author_id NOT IN (SELECT user_id FROM workspace_users WHERE workspace_id = old.workspace_id);
END;
CREATE TRIGGER daily_report_left_group AFTER DELETE ON user_group_members BEGIN
    DELETE FROM daily_report_people WHERE user_id = old.user_id AND report_id IN (
        SELECT r.id FROM daily_reports r JOIN workspace_members m ON m.workspace_id = r.workspace_id WHERE m.group_id = old.group_id
            AND NOT EXISTS (SELECT 1 FROM workspace_users w WHERE w.workspace_id = r.workspace_id AND w.user_id = old.user_id));
    UPDATE daily_reports SET author_left = 1 WHERE author_id = old.user_id
        AND workspace_id IN (SELECT workspace_id FROM workspace_members WHERE group_id = old.group_id)
        AND NOT EXISTS (SELECT 1 FROM workspace_users w WHERE w.workspace_id = daily_reports.workspace_id AND w.user_id = old.user_id);
END;
CREATE TRIGGER daily_report_author_gone AFTER UPDATE OF author_id ON daily_reports WHEN new.author_id IS NULL BEGIN
    UPDATE daily_reports SET author_left = 1 WHERE id = new.id;
END;
CREATE TRIGGER daily_report_author_left AFTER UPDATE OF author_left ON daily_reports WHEN new.author_left = 1 BEGIN
    UPDATE daily_reports SET stopped_at = COALESCE(stopped_at, unixepoch()), next_at = NULL WHERE id = new.id;
END;
