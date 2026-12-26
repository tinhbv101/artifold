CREATE TABLE poll_terms (
    page_id  TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    block_id TEXT NOT NULL,
    round    TEXT NOT NULL,
    poll     TEXT NOT NULL,
    words    TEXT NOT NULL,
    edited   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (page_id, block_id)
) WITHOUT ROWID;
CREATE TABLE poll_votes (
    page_id   TEXT NOT NULL,
    block_id  TEXT NOT NULL,
    choice_id TEXT NOT NULL,
    user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    anon      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (page_id, block_id, choice_id, user_id),
    FOREIGN KEY (page_id, block_id) REFERENCES poll_terms(page_id, block_id) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE TABLE poll_cleared (
    page_id  TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    block_id TEXT NOT NULL,
    at       INTEGER NOT NULL,
    PRIMARY KEY (page_id, block_id)
) WITHOUT ROWID;
CREATE INDEX poll_votes_user ON poll_votes(user_id, page_id, block_id);
CREATE INDEX poll_votes_voter ON poll_votes(page_id, block_id, user_id);
CREATE TRIGGER poll_terms_gone AFTER DELETE ON live_records WHEN OLD.coll = 'blocks'
BEGIN
    DELETE FROM poll_terms WHERE page_id = OLD.page_id AND block_id = OLD.id;
    DELETE FROM poll_cleared WHERE page_id = OLD.page_id AND block_id = OLD.id;
END;
