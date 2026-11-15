BEGIN;

ALTER TABLE ai_buddy.messages
    ADD COLUMN request_id uuid,
    ADD COLUMN sources jsonb NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN agent_error jsonb,
    ADD CONSTRAINT messages_sources_array
        CHECK (jsonb_typeof(sources) = 'array'),
    ADD CONSTRAINT messages_agent_error_object
        CHECK (agent_error IS NULL OR jsonb_typeof(agent_error) = 'object');

COMMIT;
