-- v6: full-text search over page titles and text; remove_diacritics 2 lets "kham" match "khám", prefix indexes speed short prefix queries.
CREATE VIRTUAL TABLE page_search USING fts5(
    page_id UNINDEXED,
    title,
    body,
    prefix = '2 3',
    tokenize = "unicode61 remove_diacritics 2"
);
