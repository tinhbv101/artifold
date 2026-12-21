CREATE TABLE semantic_settings (
    user_id     INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    provider    TEXT NOT NULL,
    model       TEXT NOT NULL,
    paused      INTEGER NOT NULL DEFAULT 0,
    capped      INTEGER NOT NULL DEFAULT 0,
    wait_until  INTEGER NOT NULL DEFAULT 0,
    budget_day  TEXT NOT NULL DEFAULT '',
    budget_used INTEGER NOT NULL DEFAULT 0,
    error       TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    FOREIGN KEY (user_id, provider) REFERENCES ai_keys(user_id, provider) ON DELETE CASCADE
);

CREATE TABLE semantic_pages (
    user_id INTEGER NOT NULL REFERENCES semantic_settings(user_id) ON DELETE CASCADE,
    page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    dirty   INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (user_id, page_id)
);
CREATE INDEX semantic_pages_page ON semantic_pages(page_id);
CREATE INDEX semantic_pages_dirty ON semantic_pages(dirty) WHERE dirty > 0;

CREATE TABLE semantic_chunks (
    user_id    INTEGER NOT NULL,
    page_id    TEXT NOT NULL,
    ord        INTEGER NOT NULL,
    start      INTEGER NOT NULL,
    hash       TEXT NOT NULL,
    vec        BLOB NOT NULL,
    model      TEXT NOT NULL,
    dims       INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, page_id, ord),
    FOREIGN KEY (user_id, page_id) REFERENCES semantic_pages(user_id, page_id) ON DELETE CASCADE
);
