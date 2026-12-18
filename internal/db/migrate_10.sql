CREATE TABLE team_channels (
    id         INTEGER PRIMARY KEY,
    kind       TEXT NOT NULL CHECK (kind IN ('slack', 'telegram')),
    name       TEXT NOT NULL,
    secret     BLOB NOT NULL,
    hint       TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
