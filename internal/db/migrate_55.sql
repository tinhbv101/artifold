CREATE TABLE glossary_terms (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    workspace_id INTEGER REFERENCES workspaces(id) ON DELETE CASCADE,
    term         TEXT NOT NULL,
    spellings    TEXT NOT NULL DEFAULT '[]',
    meaning      TEXT NOT NULL,
    page_id      TEXT REFERENCES pages(id) ON DELETE SET NULL,
    author_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
    updated_at   INTEGER NOT NULL,
    version      INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX glossary_terms_workspace ON glossary_terms(workspace_id);
CREATE INDEX glossary_terms_page ON glossary_terms(page_id) WHERE page_id IS NOT NULL;
CREATE INDEX glossary_terms_author ON glossary_terms(author_id);
ALTER TABLE users ADD COLUMN glossary_off INTEGER NOT NULL DEFAULT 0;
