-- Только для локального демо. Пароли: intern-one-demo и intern-two-demo.
-- PBKDF2-HMAC-SHA256: 600000 итераций, соль 16 байт, хеш 32 байта.
BEGIN;

INSERT INTO ai_buddy.users (
    id, login, role, team_id, password_salt, password_hash
)
VALUES
    (
        'u-1', 'intern1', 'intern', 'team-a',
        decode('39d8533543fb23823c89a64873bbe88b', 'hex'),
        decode('bc08725dd42888568b602bef7106e90e1a3ce03b49d0891fcbee1dcf2a981617', 'hex')
    ),
    (
        'u-2', 'intern2', 'intern', 'team-b',
        decode('1a1ac7d9a499fe135367fd8bfaaba856', 'hex'),
        decode('dad3416869e379f75466d7d97488f6797dcf69d02c4f12e033c9ef11f836f1b5', 'hex')
    )
ON CONFLICT (id) DO NOTHING;

COMMIT;
