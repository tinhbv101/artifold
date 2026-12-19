CREATE TABLE site_slugs (
    slug     TEXT PRIMARY KEY,
    owner_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    site_id  INTEGER REFERENCES sites(id) ON DELETE SET NULL
);
CREATE INDEX site_slugs_site ON site_slugs(site_id);
