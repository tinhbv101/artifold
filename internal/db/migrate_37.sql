CREATE TABLE tours_seen (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    tour    TEXT NOT NULL,
    PRIMARY KEY (user_id, tour)
) WITHOUT ROWID;
