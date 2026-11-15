BEGIN;

ALTER TABLE ai_buddy.conversations
    ADD CONSTRAINT conversations_id_owner_key
    UNIQUE (id, owner_id);

CREATE TABLE ai_buddy.actions (
    id                   uuid PRIMARY KEY,
    owner_id             text NOT NULL,
    conversation_id      uuid NOT NULL,
    kind                 text NOT NULL CHECK (btrim(kind) <> ''),

    args                 jsonb NOT NULL,
    public_args          jsonb NOT NULL,
    status               text NOT NULL DEFAULT 'needs_confirmation',
    result               jsonb,

    created_at           timestamptz NOT NULL,
    expires_at           timestamptz NOT NULL,
    confirmed_at         timestamptz,
    confirmed_request_id uuid UNIQUE,

    CONSTRAINT actions_conversation_owner_fk
        FOREIGN KEY (conversation_id, owner_id)
        REFERENCES ai_buddy.conversations (id, owner_id)
        ON DELETE CASCADE,

    CONSTRAINT actions_args_object
        CHECK (jsonb_typeof(args) = 'object'),

    CONSTRAINT actions_public_args_object
        CHECK (jsonb_typeof(public_args) = 'object'),

    CONSTRAINT actions_result_object
        CHECK (result IS NULL OR jsonb_typeof(result) = 'object'),

    CONSTRAINT actions_status
        CHECK (status IN (
            'needs_confirmation', 'running', 'done',
            'denied', 'failed', 'unknown'
        )),

    CONSTRAINT actions_expiry
        CHECK (expires_at > created_at),

    CONSTRAINT actions_confirmation_pair
        CHECK (
            (confirmed_at IS NULL) =
            (confirmed_request_id IS NULL)
        )
);

CREATE INDEX actions_conversation_idx
    ON ai_buddy.actions (conversation_id);

COMMIT;