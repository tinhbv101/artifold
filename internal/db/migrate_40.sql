INSERT OR IGNORE INTO live_stores(page_id, seq, bytes, records, kind) SELECT id, 0, 0, 0, live_kind FROM pages WHERE live_kind <> '';
