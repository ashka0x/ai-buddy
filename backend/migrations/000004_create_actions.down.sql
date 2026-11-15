BEGIN;

DROP TABLE ai_buddy.actions;

ALTER TABLE ai_buddy.conversations
    DROP CONSTRAINT conversations_id_owner_key;

COMMIT;