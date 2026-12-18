ALTER TABLE page_links ADD COLUMN expires_at INTEGER;
ALTER TABLE page_links ADD COLUMN password_hash BLOB;
ALTER TABLE page_links ADD COLUMN password_salt BLOB;
ALTER TABLE page_links ADD COLUMN password_iter INTEGER NOT NULL DEFAULT 0;
ALTER TABLE page_links ADD COLUMN guest_comments INTEGER NOT NULL DEFAULT 0;

CREATE TABLE page_guest_comments (
    id         INTEGER PRIMARY KEY,
    page_id    TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    body       TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    hidden     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX page_guest_comments_page_id ON page_guest_comments(page_id, id);

CREATE TABLE notifications_v13 (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL CHECK (kind IN ('mention', 'reply', 'comment', 'share')),
    page_id    TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    actor_id   INTEGER NOT NULL,
    ref        TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    read_at    INTEGER
);
INSERT INTO notifications_v13 SELECT id, user_id, kind, page_id, actor_id, ref, created_at, read_at FROM notifications;
DROP TABLE notifications;
ALTER TABLE notifications_v13 RENAME TO notifications;
CREATE INDEX notifications_user_id ON notifications(user_id, id);
