ALTER TABLE page_links ADD COLUMN gen INTEGER NOT NULL DEFAULT 0;

CREATE TABLE page_link_saved (
    page_id        TEXT PRIMARY KEY REFERENCES pages(id) ON DELETE CASCADE,
    expires_at     INTEGER,
    password_hash  BLOB,
    password_salt  BLOB,
    password_iter  INTEGER NOT NULL DEFAULT 0,
    guest_comments INTEGER NOT NULL DEFAULT 0
);
