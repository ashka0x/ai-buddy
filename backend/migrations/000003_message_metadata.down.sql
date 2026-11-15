BEGIN;

ALTER TABLE ai_buddy.messages
    DROP CONSTRAINT messages_agent_error_object,
    DROP CONSTRAINT messages_sources_array,
    DROP COLUMN agent_error,
    DROP COLUMN sources,
    DROP COLUMN request_id;

COMMIT;
