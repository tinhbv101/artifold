CREATE TABLE page_guests (
    page_id    TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    email      TEXT NOT NULL,
    role       TEXT NOT NULL CHECK (role IN ('view', 'comment', 'edit')),
    invited_by INTEGER NOT NULL REFERENCES users(id),
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    PRIMARY KEY (page_id, email)
);
CREATE INDEX page_guests_email ON page_guests(email);

CREATE VIEW guest_users AS
    SELECT u.id AS user_id FROM users u
    WHERE EXISTS (SELECT 1 FROM page_guests g WHERE g.email = u.email)
        AND NOT EXISTS (SELECT 1 FROM allowed_emails a WHERE a.email = u.email);

DROP VIEW page_access;
CREATE VIEW page_access AS
    SELECT p.id AS page_id, p.owner_id AS user_id, 3 AS rank, 'owner' AS via FROM pages p
        WHERE p.owner_id NOT IN (SELECT user_id FROM guest_users)
    UNION ALL
    SELECT s.page_id, u.id, CASE s.role WHEN 'edit' THEN 2 ELSE 1 END, 'share'
        FROM page_shares s JOIN users u ON u.email = s.email
        WHERE u.id NOT IN (SELECT user_id FROM guest_users)
    UNION ALL
    SELECT g.page_id, m.user_id, CASE g.role WHEN 'edit' THEN 2 ELSE 1 END, 'share'
        FROM page_group_shares g JOIN user_group_members m ON m.group_id = g.group_id
        WHERE m.user_id NOT IN (SELECT user_id FROM guest_users)
    UNION ALL
    SELECT p.id, u.id, CASE p.team_access WHEN 'edit' THEN 2 ELSE 1 END, 'team'
        FROM pages p JOIN users u WHERE p.team_access IS NOT NULL AND p.workspace_id IS NULL
            AND u.id NOT IN (SELECT user_id FROM guest_users)
    UNION ALL
    SELECT p.id, w.user_id, CASE p.team_access WHEN 'edit' THEN 2 ELSE 1 END, 'team'
        FROM pages p JOIN workspace_users w ON w.workspace_id = p.workspace_id WHERE p.team_access IS NOT NULL
            AND w.user_id NOT IN (SELECT user_id FROM guest_users)
    UNION ALL
    SELECT g.page_id, u.id, CASE g.role WHEN 'edit' THEN 2 ELSE 1 END, CASE g.role WHEN 'view' THEN 'guest_view' ELSE 'guest' END
        FROM page_guests g JOIN users u ON u.email = g.email
        WHERE g.expires_at > unixepoch();
