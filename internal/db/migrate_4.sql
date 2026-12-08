-- v4: a user's Notion token and the named Notion data sources each page reads.
CREATE TABLE notion_connections (
    user_id        INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    token_enc      BLOB NOT NULL,        -- AES-256-GCM, nonce prepended
    workspace_name TEXT NOT NULL,
    created_at     INTEGER NOT NULL
);

CREATE TABLE page_data_sources (
    page_id        TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    data_source_id TEXT NOT NULL,
    title          TEXT NOT NULL,        -- Notion data source title, for the UI
    properties     TEXT NOT NULL DEFAULT '[]',  -- JSON array of property names; empty = all
    created_at     INTEGER NOT NULL,
    PRIMARY KEY (page_id, name)
);
