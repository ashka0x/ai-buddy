package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/actions"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ActionRepository struct {
	pool         *pgxpool.Pool
	queryTimeout time.Duration
}

var _ actions.Repository = (*ActionRepository)(nil)

func NewActionRepository(
	pool *pgxpool.Pool,
	queryTimeout time.Duration,
) *ActionRepository {
	return &ActionRepository{
		pool:         pool,
		queryTimeout: queryTimeout,
	}
}

const actionColumns = `
	id::text,
	owner_id,
	conversation_id::text,
	kind,
	args,
	public_args,
	status,
	result,
	created_at,
	expires_at,
	confirmed_at,
	confirmed_request_id::text
`

func (r *ActionRepository) Create(
	ctx context.Context,
	action actions.Action,
) error {
	if action.Status != actions.NeedsConfirmation ||
		action.ConfirmedAt != nil ||
		action.ConfirmedRequestID != nil ||
		action.Result != nil {
		return apperr.ErrInvalidArgument
	}

	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	const query = `
		INSERT INTO ai_buddy.actions (
			id, owner_id, conversation_id, kind,
			args, public_args, created_at, expires_at
		)
		SELECT
			$1, c.owner_id, c.id, $4,
			$5, $6, $7, $8
		FROM ai_buddy.conversations AS c
		WHERE c.id = $3 AND c.owner_id = $2
	`

	tag, err := r.pool.Exec(
		ctx, query,
		action.ID,
		action.OwnerID,
		action.ConversationID,
		action.Kind,
		action.Args,
		action.PublicArgs,
		action.CreatedAt,
		action.ExpiresAt,
	)
	if err != nil {
		return fmt.Errorf("create action: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return apperr.ErrNotFound
	}

	return nil
}

func (r *ActionRepository) Find(
	ctx context.Context,
	id, ownerID, conversationID string,
) (actions.Action, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	return scanAction(r.pool.QueryRow(
		ctx,
		`SELECT `+actionColumns+`
		 FROM ai_buddy.actions
		 WHERE id = $1
		   AND owner_id = $2
		   AND conversation_id = $3`,
		id, ownerID, conversationID,
	))
}

// Confirm блокирует строку до завершения транзакции: из конкурентных подтверждений
// только одно запишет исходный request_id и вернёт true. Выполнение не запускается.
func (r *ActionRepository) Confirm(
	ctx context.Context,
	id, ownerID, conversationID, requestID string,
	now time.Time,
) (actions.Action, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return actions.Action{}, false,
			fmt.Errorf("begin action confirmation: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	action, err := scanAction(tx.QueryRow(
		ctx,
		`SELECT `+actionColumns+`
		 FROM ai_buddy.actions
		 WHERE id = $1
		   AND owner_id = $2
		   AND conversation_id = $3
		 FOR UPDATE`,
		id, ownerID, conversationID,
	))
	if err != nil {
		return actions.Action{}, false, err
	}

	fresh, err := action.Confirm(requestID, now)
	if err != nil {
		return actions.Action{}, false, err
	}

	if fresh {
		_, err = tx.Exec(
			ctx,
			`UPDATE ai_buddy.actions
			 SET confirmed_at = $2,
			     confirmed_request_id = $3
			 WHERE id = $1`,
			action.ID,
			action.ConfirmedAt,
			action.ConfirmedRequestID,
		)
		if err != nil {
			return actions.Action{}, false,
				fmt.Errorf("confirm action: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return actions.Action{}, false,
			fmt.Errorf("commit action confirmation: %w", err)
	}

	return action, fresh, nil
}

func scanAction(row pgx.Row) (actions.Action, error) {
	var action actions.Action
	var status string

	err := row.Scan(
		&action.ID,
		&action.OwnerID,
		&action.ConversationID,
		&action.Kind,
		&action.Args,
		&action.PublicArgs,
		&status,
		&action.Result,
		&action.CreatedAt,
		&action.ExpiresAt,
		&action.ConfirmedAt,
		&action.ConfirmedRequestID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return actions.Action{}, apperr.ErrNotFound
	}
	if err != nil {
		return actions.Action{},
			fmt.Errorf("read action: %w", err)
	}

	action.Status = actions.Status(status)
	return action, nil
}
