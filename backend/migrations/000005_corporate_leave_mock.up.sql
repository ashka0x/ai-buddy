BEGIN;

-- Синтетический корпоративный сервис: одна заявка на ID действия.
CREATE TABLE ai_buddy.mock_leave_requests (
    action_id uuid PRIMARY KEY REFERENCES ai_buddy.actions(id) ON DELETE CASCADE,
    owner_id text NOT NULL REFERENCES ai_buddy.users(id),
    leave_date date NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

COMMIT;
