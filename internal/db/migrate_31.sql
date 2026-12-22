ALTER TABLE notifications ADD COLUMN snoozed_until INTEGER;
CREATE INDEX notifications_snoozed ON notifications(snoozed_until) WHERE snoozed_until IS NOT NULL;

CREATE TABLE page_watch (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    mode    TEXT NOT NULL CHECK (mode IN ('watch', 'mute')),
    PRIMARY KEY (user_id, page_id)
);
CREATE INDEX page_watch_page ON page_watch(page_id);
CREATE INDEX live_records_comments ON live_records(page_id, id) WHERE coll = 'comments';
