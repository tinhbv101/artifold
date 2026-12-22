ALTER TABLE live_stores ADD COLUMN kind TEXT NOT NULL DEFAULT '';

UPDATE live_stores SET kind = (SELECT p.live_kind FROM pages p WHERE p.id = live_stores.page_id);

UPDATE live_stores SET kind = COALESCE(
    (SELECT s.kind FROM live_snapshots s WHERE s.page_id = live_stores.page_id ORDER BY s.created_at DESC, s.id DESC LIMIT 1),
    (SELECT CASE
        WHEN sum(r.coll = 'elements') > 0 THEN 'board'
        WHEN sum(r.coll = 'artboards') > 0 THEN 'design'
        WHEN sum(r.coll = 'blocks') > 0 THEN 'doc'
        WHEN sum(r.coll = 'columns') > 0 THEN 'tasks'
        WHEN sum(r.coll = 'fields') > 0 THEN 'form'
        WHEN sum(r.coll = 'props') > 0 THEN 'db'
        WHEN sum(r.coll IN ('tabs', 'rows', 'cols')) > 0 THEN 'sheet'
        END FROM live_records r WHERE r.page_id = live_stores.page_id),
    '') WHERE kind = '';

INSERT OR IGNORE INTO live_stores(page_id, seq, bytes, records, kind) SELECT DISTINCT page_id, 0, 0, 0, 'doc' FROM live_drafts;
