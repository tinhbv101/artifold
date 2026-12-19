CREATE TABLE review_rounds (
    page_id      TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    round        INTEGER NOT NULL,
    requested_by INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    note         TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL,
    created_at   INTEGER NOT NULL,
    PRIMARY KEY (page_id, round)
);
CREATE INDEX review_rounds_status ON review_rounds(status);

CREATE TABLE review_reviewers (
    page_id     TEXT NOT NULL,
    round       INTEGER NOT NULL,
    reviewer_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    decision    TEXT NOT NULL DEFAULT 'pending',
    note        TEXT NOT NULL DEFAULT '',
    decided_at  INTEGER,
    PRIMARY KEY (page_id, round, reviewer_id),
    FOREIGN KEY (page_id, round) REFERENCES review_rounds(page_id, round) ON DELETE CASCADE
);
CREATE INDEX review_reviewers_user ON review_reviewers(reviewer_id, decision);

CREATE TABLE page_views_user (
    page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    day     TEXT NOT NULL,
    at      INTEGER NOT NULL,
    PRIMARY KEY (page_id, user_id, day)
);
CREATE INDEX page_views_user_day ON page_views_user(day);

CREATE TABLE page_views_public (
    page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    day     TEXT NOT NULL,
    count   INTEGER NOT NULL,
    PRIMARY KEY (page_id, day)
);
CREATE INDEX page_views_public_day ON page_views_public(day);

CREATE TABLE notifications_v15 (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,
    page_id    TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    actor_id   INTEGER NOT NULL,
    ref        TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    read_at    INTEGER
);
INSERT INTO notifications_v15 SELECT id, user_id, kind, page_id, actor_id, ref, created_at, read_at FROM notifications;
DROP TABLE notifications;
ALTER TABLE notifications_v15 RENAME TO notifications;
CREATE INDEX notifications_user_id ON notifications(user_id, id);
