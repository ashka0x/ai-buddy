BEGIN;

CREATE TABLE ai_buddy.conversations (
    id         uuid PRIMARY KEY,
    owner_id   text NOT NULL REFERENCES ai_buddy.users(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX conversations_owner_updated_idx
    ON ai_buddy.conversations (owner_id, updated_at DESC, id DESC);

CREATE TABLE ai_buddy.messages (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    conversation_id uuid NOT NULL
                    REFERENCES ai_buddy.conversations(id)
                    ON DELETE CASCADE,
    role            text NOT NULL
                    CHECK (role IN ('user', 'assistant')),
    content         text NOT NULL CHECK (content <> ''),
    created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX messages_conversation_id_idx
    ON ai_buddy.messages (conversation_id, id DESC);

COMMIT;