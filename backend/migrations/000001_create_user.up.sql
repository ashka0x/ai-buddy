BEGIN;

CREATE SCHEMA ai_buddy;

CREATE TABLE ai_buddy.users (
    id            text PRIMARY KEY,
    login         text NOT NULL UNIQUE,
    role          text NOT NULL
                  CHECK (role IN ('intern', 'mentor', 'admin')),
    team_id       text,
    password_salt bytea NOT NULL
                  CHECK (octet_length(password_salt) = 16),
    password_hash bytea NOT NULL
                  CHECK (octet_length(password_hash) = 32)
);

COMMIT;