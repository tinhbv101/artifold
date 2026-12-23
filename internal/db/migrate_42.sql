ALTER TABLE users ADD COLUMN passkey_handle BLOB;
CREATE UNIQUE INDEX users_passkey_handle ON users(passkey_handle) WHERE passkey_handle IS NOT NULL;

CREATE TABLE passkeys (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    credential_id BLOB NOT NULL UNIQUE,
    credential    TEXT NOT NULL,
    name          TEXT NOT NULL,
    created_at    INTEGER NOT NULL,
    last_used_at  INTEGER,
    added_with    INTEGER,
    added_with_name TEXT NOT NULL DEFAULT ''
);
CREATE INDEX passkeys_user_id ON passkeys(user_id);
ALTER TABLE sessions ADD COLUMN passkey_id INTEGER REFERENCES passkeys(id) ON DELETE CASCADE;
CREATE INDEX sessions_passkey_id ON sessions(passkey_id) WHERE passkey_id IS NOT NULL;
ALTER TABLE mobile_codes ADD COLUMN passkey_id INTEGER REFERENCES passkeys(id) ON DELETE CASCADE;

CREATE TABLE passkey_spent (
    challenge  TEXT PRIMARY KEY,
    expires_at INTEGER NOT NULL
);

CREATE TABLE notifications_v42 (
    id            INTEGER PRIMARY KEY,
    user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind          TEXT NOT NULL,
    page_id       TEXT REFERENCES pages(id) ON DELETE CASCADE,
    actor_id      INTEGER NOT NULL,
    ref           TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    read_at       INTEGER,
    snoozed_until INTEGER
);
INSERT INTO notifications_v42 SELECT id, user_id, kind, page_id, actor_id, ref, created_at, read_at, snoozed_until FROM notifications;
DROP TABLE notifications;
ALTER TABLE notifications_v42 RENAME TO notifications;
CREATE INDEX notifications_user_id ON notifications(user_id, id);
CREATE INDEX notifications_snoozed ON notifications(snoozed_until) WHERE snoozed_until IS NOT NULL;
