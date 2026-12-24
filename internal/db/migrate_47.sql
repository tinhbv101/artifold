CREATE TABLE file_reads (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    attachment_id INTEGER NOT NULL UNIQUE REFERENCES attachments(id) ON DELETE CASCADE,
    state         TEXT NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'done', 'unreadable', 'empty')),
    tries         INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX file_reads_waiting ON file_reads(tries, id) WHERE state = 'waiting';

CREATE VIRTUAL TABLE file_search USING fts5(body, prefix = '2 3', tokenize = "unicode61 remove_diacritics 2");

CREATE TRIGGER file_reads_new AFTER INSERT ON attachments
WHEN NEW.content_type IN ('application/pdf', 'text/plain', 'text/csv', 'text/markdown',
    'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
    'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet')
BEGIN
    INSERT INTO file_reads(attachment_id) VALUES (NEW.id);
END;

CREATE TRIGGER file_reads_gone AFTER DELETE ON file_reads
BEGIN
    DELETE FROM file_search WHERE rowid = OLD.id;
END;

INSERT INTO file_reads(attachment_id) SELECT id FROM attachments
WHERE content_type IN ('application/pdf', 'text/plain', 'text/csv', 'text/markdown',
    'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
    'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet')
ORDER BY id;

CREATE TABLE comment_refs (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    kind    TEXT NOT NULL CHECK (kind IN ('page', 'guest', 'file', 'live')),
    page_id TEXT NOT NULL,
    ref     TEXT NOT NULL,
    UNIQUE (page_id, kind, ref)
);

CREATE VIRTUAL TABLE comment_search USING fts5(body, prefix = '2 3', tokenize = "unicode61 remove_diacritics 2");

CREATE TRIGGER comment_refs_gone AFTER DELETE ON comment_refs
BEGIN
    DELETE FROM comment_search WHERE rowid = OLD.id;
END;

CREATE VIEW comment_put AS SELECT page_id, kind, ref, '' AS body FROM comment_refs;

CREATE TRIGGER comment_put_new INSTEAD OF INSERT ON comment_put
BEGIN
    DELETE FROM comment_refs WHERE page_id = NEW.page_id AND kind = NEW.kind AND ref = NEW.ref;
    INSERT INTO comment_refs(page_id, kind, ref) VALUES (NEW.page_id, NEW.kind, NEW.ref);
    INSERT INTO comment_search(rowid, body)
        SELECT id, replace(replace(NEW.body, char(2), ' '), char(3), ' ') FROM comment_refs
        WHERE page_id = NEW.page_id AND kind = NEW.kind AND ref = NEW.ref;
END;

CREATE TRIGGER page_comments_new AFTER INSERT ON page_comments
BEGIN
    INSERT INTO comment_put VALUES (NEW.page_id, 'page', CAST(NEW.id AS TEXT), NEW.body);
END;
CREATE TRIGGER page_comments_edit AFTER UPDATE OF body ON page_comments
BEGIN
    INSERT INTO comment_put VALUES (NEW.page_id, 'page', CAST(NEW.id AS TEXT), NEW.body);
END;
CREATE TRIGGER page_comments_gone AFTER DELETE ON page_comments
BEGIN
    DELETE FROM comment_refs WHERE page_id = OLD.page_id AND kind = 'page' AND ref = CAST(OLD.id AS TEXT);
END;

CREATE TRIGGER page_guest_comments_new AFTER INSERT ON page_guest_comments
BEGIN
    INSERT INTO comment_put VALUES (NEW.page_id, 'guest', CAST(NEW.id AS TEXT), NEW.body);
END;
CREATE TRIGGER page_guest_comments_gone AFTER DELETE ON page_guest_comments
BEGIN
    DELETE FROM comment_refs WHERE page_id = OLD.page_id AND kind = 'guest' AND ref = CAST(OLD.id AS TEXT);
END;

CREATE TRIGGER attachment_comments_new AFTER INSERT ON attachment_comments
BEGIN
    INSERT INTO comment_put SELECT page_id, 'file', CAST(NEW.id AS TEXT), NEW.body FROM attachments WHERE id = NEW.attachment_id;
END;
CREATE TRIGGER attachment_comments_gone AFTER DELETE ON attachment_comments
BEGIN
    DELETE FROM comment_refs WHERE kind = 'file' AND ref = CAST(OLD.id AS TEXT);
END;
CREATE INDEX comment_refs_file ON comment_refs(ref) WHERE kind = 'file';

CREATE TRIGGER live_comments_new AFTER INSERT ON live_records WHEN NEW.coll = 'comments'
BEGIN
    INSERT INTO comment_put SELECT NEW.page_id, 'live', NEW.id, json_extract(NEW.data, '$.text')
        WHERE NEW.deleted = 0 AND CASE WHEN json_valid(NEW.data)
            THEN json_type(NEW.data, '$.text') = 'text' AND json_extract(NEW.data, '$.gone') IS NOT 1 ELSE 0 END;
END;
CREATE TRIGGER live_comments_edit AFTER UPDATE ON live_records
WHEN NEW.coll = 'comments' AND (NEW.data IS NOT OLD.data OR NEW.deleted <> OLD.deleted)
BEGIN
    DELETE FROM comment_refs WHERE page_id = OLD.page_id AND kind = 'live' AND ref = OLD.id;
    INSERT INTO comment_put SELECT NEW.page_id, 'live', NEW.id, json_extract(NEW.data, '$.text')
        WHERE NEW.deleted = 0 AND CASE WHEN json_valid(NEW.data)
            THEN json_type(NEW.data, '$.text') = 'text' AND json_extract(NEW.data, '$.gone') IS NOT 1 ELSE 0 END;
END;
CREATE TRIGGER live_comments_gone AFTER DELETE ON live_records WHEN OLD.coll = 'comments'
BEGIN
    DELETE FROM comment_refs WHERE page_id = OLD.page_id AND kind = 'live' AND ref = OLD.id;
END;

INSERT INTO comment_put
    SELECT page_id, 'page', CAST(id AS TEXT), body FROM page_comments
    UNION ALL SELECT page_id, 'guest', CAST(id AS TEXT), body FROM page_guest_comments
    UNION ALL SELECT a.page_id, 'file', CAST(c.id AS TEXT), c.body FROM attachment_comments c JOIN attachments a ON a.id = c.attachment_id
    UNION ALL SELECT page_id, 'live', id, json_extract(data, '$.text') FROM live_records
        WHERE coll = 'comments' AND deleted = 0 AND CASE WHEN json_valid(data)
            THEN json_type(data, '$.text') = 'text' AND json_extract(data, '$.gone') IS NOT 1 ELSE 0 END;
