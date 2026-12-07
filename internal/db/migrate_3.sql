-- v3: one-time codes for the mobile sign-in; only a hash of the code is kept.
CREATE TABLE mobile_codes (
    code_hash  TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    challenge  TEXT NOT NULL,
    expires_at INTEGER NOT NULL
);
