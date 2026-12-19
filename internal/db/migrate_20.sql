CREATE TABLE sites (
    id         INTEGER PRIMARY KEY,
    owner_id   INTEGER NOT NULL REFERENCES users(id),
    slug       TEXT NOT NULL UNIQUE,
    title      TEXT NOT NULL,
    theme      TEXT NOT NULL DEFAULT 'light',
    accent     TEXT NOT NULL DEFAULT 'clay',
    home_page  TEXT NOT NULL DEFAULT '',
    published  INTEGER NOT NULL DEFAULT 0,
    gen        INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE INDEX sites_owner ON sites(owner_id);

CREATE TABLE site_pages (
    id        INTEGER PRIMARY KEY,
    site_id   INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    page_id   TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    parent_id INTEGER REFERENCES site_pages(id) ON DELETE SET NULL,
    position  INTEGER NOT NULL,
    label     TEXT NOT NULL DEFAULT '',
    slug      TEXT,
    UNIQUE (site_id, page_id),
    UNIQUE (site_id, slug)
);

CREATE INDEX site_pages_page ON site_pages(page_id);
