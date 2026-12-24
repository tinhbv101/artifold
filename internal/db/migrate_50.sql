CREATE TABLE known_devices (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash   TEXT NOT NULL,
    last_seen_at INTEGER NOT NULL,
    UNIQUE (user_id, token_hash)
);

CREATE TABLE sessions_v50 (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    token_hash   TEXT NOT NULL UNIQUE,
    user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at   INTEGER NOT NULL,
    created_at   INTEGER NOT NULL,
    passkey_id   INTEGER REFERENCES passkeys(id) ON DELETE CASCADE,
    device_id    INTEGER REFERENCES known_devices(id) ON DELETE SET NULL,
    method       TEXT NOT NULL DEFAULT '',
    client       TEXT NOT NULL DEFAULT '',
    system       TEXT NOT NULL DEFAULT '',
    network      TEXT NOT NULL DEFAULT '',
    last_used_at INTEGER
);
INSERT INTO sessions_v50(token_hash, user_id, expires_at, created_at, passkey_id)
    SELECT token_hash, user_id, expires_at, created_at, passkey_id FROM sessions ORDER BY created_at;
DROP TABLE sessions;
ALTER TABLE sessions_v50 RENAME TO sessions;
CREATE INDEX sessions_user_id ON sessions(user_id);
CREATE INDEX sessions_passkey_id ON sessions(passkey_id) WHERE passkey_id IS NOT NULL;
CREATE INDEX sessions_device_id ON sessions(device_id) WHERE device_id IS NOT NULL;

ALTER TABLE push_devices ADD COLUMN session_id INTEGER REFERENCES sessions(id) ON DELETE CASCADE;
CREATE INDEX push_devices_session_id ON push_devices(session_id) WHERE session_id IS NOT NULL;

ALTER TABLE mobile_codes ADD COLUMN method TEXT NOT NULL DEFAULT '';
ALTER TABLE mobile_codes ADD COLUMN client TEXT NOT NULL DEFAULT '';
ALTER TABLE mobile_codes ADD COLUMN system TEXT NOT NULL DEFAULT '';
ALTER TABLE mobile_codes ADD COLUMN network TEXT NOT NULL DEFAULT '';
ALTER TABLE mobile_codes ADD COLUMN device_hash TEXT NOT NULL DEFAULT '';

ALTER TABLE users ADD COLUMN signed_in INTEGER NOT NULL DEFAULT 0;
UPDATE users SET signed_in = 1 WHERE last_login_at IS NOT NULL;
