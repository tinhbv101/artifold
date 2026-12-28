CREATE TABLE time_off (
    id       INTEGER PRIMARY KEY,
    user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    from_day TEXT NOT NULL,
    to_day   TEXT NOT NULL CHECK (to_day >= from_day),
    part     INTEGER NOT NULL CHECK (part BETWEEN 1 AND 3),
    UNIQUE (user_id, from_day, to_day, part)
);
CREATE INDEX time_off_days ON time_off(to_day, from_day);
CREATE TABLE team_holidays (
    id       INTEGER PRIMARY KEY,
    from_day TEXT NOT NULL,
    to_day   TEXT NOT NULL CHECK (to_day >= from_day),
    name     TEXT NOT NULL,
    UNIQUE (from_day, to_day, name)
);
