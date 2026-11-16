package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/actions"
)

func (r *ActionRepository) FindOwned(ctx context.Context, id, ownerID string) (actions.Action, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	return scanAction(r.pool.QueryRow(ctx, `SELECT `+actionColumns+` FROM ai_buddy.actions WHERE id=$1 AND owner_id=$2`, id, ownerID))
}

func (r *ActionRepository) List(ctx context.Context, ownerID, conversationID string) ([]actions.Action, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	var exists bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ai_buddy.conversations WHERE id=$1 AND owner_id=$2)`, conversationID, ownerID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, apperr.ErrNotFound
	}
	rows, err := r.pool.Query(ctx, `SELECT `+actionColumns+` FROM ai_buddy.actions WHERE owner_id=$1 AND conversation_id=$2 ORDER BY created_at DESC, id DESC LIMIT 100`, ownerID, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]actions.Action, 0)
	for rows.Next() {
		a, err := scanAction(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

// Claim допускает только одно из конкурентных исполнений. ID обращения должен
// совпадать с первым подтверждением; обычное сообщение выполнить действие не может.
func (r *ActionRepository) Claim(ctx context.Context, id, ownerID, conversationID, requestID string, now time.Time) (actions.Action, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return actions.Action{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	a, err := scanAction(tx.QueryRow(ctx, `SELECT `+actionColumns+` FROM ai_buddy.actions WHERE id=$1 AND owner_id=$2 AND conversation_id=$3 FOR UPDATE`, id, ownerID, conversationID))
	if err != nil {
		return actions.Action{}, false, err
	}
	if a.ConfirmedAt == nil || a.ConfirmedRequestID == nil {
		return actions.Action{}, false, actions.ErrConfirmationRequired
	}
	if *a.ConfirmedRequestID != requestID {
		return actions.Action{}, false, apperr.ErrForbidden
	}
	if a.Status != actions.NeedsConfirmation {
		return a, false, nil
	}
	if !now.Before(a.ExpiresAt) {
		return actions.Action{}, false, actions.ErrExpired
	}
	_, err = tx.Exec(ctx, `UPDATE ai_buddy.actions SET status='running' WHERE id=$1`, id)
	if err != nil {
		return actions.Action{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return actions.Action{}, false, err
	}
	a.Status = actions.Running
	return a, true, nil
}

func (r *ActionRepository) Finish(ctx context.Context, id, ownerID, conversationID string, status actions.Status, result json.RawMessage) (actions.Action, error) {
	if status != actions.Done && status != actions.Failed && status != actions.Denied && status != actions.Unknown {
		return actions.Action{}, apperr.ErrInvalidArgument
	}
	var object map[string]any
	if json.Unmarshal(result, &object) != nil || object == nil {
		return actions.Action{}, apperr.ErrInvalidArgument
	}
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	return scanAction(r.pool.QueryRow(ctx, `UPDATE ai_buddy.actions SET status=$4, result=$5 WHERE id=$1 AND owner_id=$2 AND conversation_id=$3 AND status='running' RETURNING `+actionColumns, id, ownerID, conversationID, status, result))
}
