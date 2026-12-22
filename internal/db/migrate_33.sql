ALTER TABLE pages ADD COLUMN parent_id TEXT REFERENCES pages(id) ON DELETE SET NULL;
ALTER TABLE pages ADD COLUMN position INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pages ADD COLUMN inherit_access INTEGER NOT NULL DEFAULT 0;
CREATE INDEX pages_parent ON pages(parent_id, position) WHERE parent_id IS NOT NULL;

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
        WHERE g.expires_at > unixepoch()
    UNION ALL
    SELECT c.id, +s.owner_id, 2, 'share' FROM pages c CROSS JOIN pages s
        WHERE c.inherit_access = 1 AND c.parent_id IS NOT NULL AND s.owner_id NOT IN (SELECT user_id FROM guest_users) AND s.id IN (
            WITH RECURSIVE chain(id, depth) AS (
                SELECT c.parent_id, 1
                UNION ALL
                SELECT a.parent_id, chain.depth + 1 FROM chain JOIN pages a ON a.id = chain.id
                    WHERE a.inherit_access = 1 AND a.parent_id IS NOT NULL AND a.deleted_at IS NULL AND chain.depth < 20
            )
            SELECT chain.id FROM chain JOIN pages a ON a.id = chain.id WHERE a.deleted_at IS NULL)
    UNION ALL
    SELECT c.id, u.id, CASE sh.role WHEN 'edit' THEN 2 ELSE 1 END, 'share'
        FROM pages c CROSS JOIN page_shares sh JOIN users u ON u.email = sh.email
        WHERE c.inherit_access = 1 AND c.parent_id IS NOT NULL AND u.id NOT IN (SELECT user_id FROM guest_users) AND sh.page_id IN (
            WITH RECURSIVE chain(id, depth) AS (
                SELECT c.parent_id, 1
                UNION ALL
                SELECT a.parent_id, chain.depth + 1 FROM chain JOIN pages a ON a.id = chain.id
                    WHERE a.inherit_access = 1 AND a.parent_id IS NOT NULL AND a.deleted_at IS NULL AND chain.depth < 20
            )
            SELECT chain.id FROM chain JOIN pages a ON a.id = chain.id WHERE a.deleted_at IS NULL)
    UNION ALL
    SELECT c.id, m.user_id, CASE g.role WHEN 'edit' THEN 2 ELSE 1 END, 'share'
        FROM pages c CROSS JOIN page_group_shares g JOIN user_group_members m ON m.group_id = g.group_id
        WHERE c.inherit_access = 1 AND c.parent_id IS NOT NULL AND m.user_id NOT IN (SELECT user_id FROM guest_users) AND g.page_id IN (
            WITH RECURSIVE chain(id, depth) AS (
                SELECT c.parent_id, 1
                UNION ALL
                SELECT a.parent_id, chain.depth + 1 FROM chain JOIN pages a ON a.id = chain.id
                    WHERE a.inherit_access = 1 AND a.parent_id IS NOT NULL AND a.deleted_at IS NULL AND chain.depth < 20
            )
            SELECT chain.id FROM chain JOIN pages a ON a.id = chain.id WHERE a.deleted_at IS NULL)
    UNION ALL
    SELECT c.id, u.id, CASE s.team_access WHEN 'edit' THEN 2 ELSE 1 END, 'team'
        FROM pages c CROSS JOIN pages s JOIN users u
        WHERE c.inherit_access = 1 AND c.parent_id IS NOT NULL AND s.team_access IS NOT NULL AND +s.workspace_id IS NULL
            AND u.id NOT IN (SELECT user_id FROM guest_users) AND s.id IN (
            WITH RECURSIVE chain(id, depth) AS (
                SELECT c.parent_id, 1
                UNION ALL
                SELECT a.parent_id, chain.depth + 1 FROM chain JOIN pages a ON a.id = chain.id
                    WHERE a.inherit_access = 1 AND a.parent_id IS NOT NULL AND a.deleted_at IS NULL AND chain.depth < 20
            )
            SELECT chain.id FROM chain JOIN pages a ON a.id = chain.id WHERE a.deleted_at IS NULL)
    UNION ALL
    SELECT c.id, w.user_id, CASE s.team_access WHEN 'edit' THEN 2 ELSE 1 END, 'team'
        FROM pages c CROSS JOIN pages s JOIN workspace_users w ON w.workspace_id = s.workspace_id
        WHERE c.inherit_access = 1 AND c.parent_id IS NOT NULL AND s.team_access IS NOT NULL
            AND w.user_id NOT IN (SELECT user_id FROM guest_users) AND s.id IN (
            WITH RECURSIVE chain(id, depth) AS (
                SELECT c.parent_id, 1
                UNION ALL
                SELECT a.parent_id, chain.depth + 1 FROM chain JOIN pages a ON a.id = chain.id
                    WHERE a.inherit_access = 1 AND a.parent_id IS NOT NULL AND a.deleted_at IS NULL AND chain.depth < 20
            )
            SELECT chain.id FROM chain JOIN pages a ON a.id = chain.id WHERE a.deleted_at IS NULL);
