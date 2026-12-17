CREATE TABLE team_library (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL,
    author_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    elements   TEXT NOT NULL,
    preview    TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
