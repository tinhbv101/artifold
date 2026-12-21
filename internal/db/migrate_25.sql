CREATE TABLE page_comment_reactions (
    comment_id INTEGER NOT NULL REFERENCES page_comments(id) ON DELETE CASCADE,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    emoji      TEXT NOT NULL,
    PRIMARY KEY (comment_id, user_id, emoji)
) WITHOUT ROWID;
