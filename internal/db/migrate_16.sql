CREATE TABLE page_refs (
    from_page TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    to_page   TEXT NOT NULL,
    PRIMARY KEY (from_page, to_page)
);

CREATE INDEX page_refs_to ON page_refs(to_page);

DELETE FROM page_search;
