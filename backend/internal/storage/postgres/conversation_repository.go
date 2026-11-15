package postgres

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/chat"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ConversationRepository struct {
	pool         *pgxpool.Pool
	queryTimeout time.Duration
}

var _ chat.ConversationRepository = (*ConversationRepository)(nil)

func NewConversationRepository(
	pool *pgxpool.Pool,
	queryTimeout time.Duration,
) *ConversationRepository {
	return &ConversationRepository{
		pool:         pool,
		queryTimeout: queryTimeout,
	}
}

func (r *ConversationRepository) CreateConversation(
	ctx context.Context,
	id, ownerID string,
) (chat.Conversation, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	const query = `
		INSERT INTO ai_buddy.conversations (id, owner_id)
		VALUES ($1, $2)
		RETURNING id::text, owner_id, created_at, updated_at
	`

	var conversation chat.Conversation

	err := r.pool.QueryRow(ctx, query, id, ownerID).Scan(
		&conversation.ID,
		&conversation.OwnerID,
		&conversation.CreatedAt,
		&conversation.UpdatedAt,
	)
	if err != nil {
		return chat.Conversation{}, fmt.Errorf(
			"create conversation: %w", err,
		)
	}

	return conversation, nil
}

func (r *ConversationRepository) FindConversation(
	ctx context.Context,
	id, ownerID string,
) (chat.Conversation, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	const query = `
		SELECT id::text, owner_id, created_at, updated_at
		FROM ai_buddy.conversations
		WHERE id = $1 AND owner_id = $2
	`

	var conversation chat.Conversation

	err := r.pool.QueryRow(ctx, query, id, ownerID).Scan(
		&conversation.ID,
		&conversation.OwnerID,
		&conversation.CreatedAt,
		&conversation.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return chat.Conversation{}, apperr.ErrNotFound
		}

		return chat.Conversation{}, fmt.Errorf(
			"find conversation: %w", err,
		)
	}

	return conversation, nil
}

func (r *ConversationRepository) RecentMessages(
	ctx context.Context,
	conversationID, ownerID string,
) ([]chat.Message, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	// Отличаем доступный пустой диалог от недоступного.
	if _, err := r.FindConversation(
		ctx, conversationID, ownerID,
	); err != nil {
		return nil, err
	}

	const query = `
		SELECT
			m.id,
			m.conversation_id::text,
			m.role,
			m.content,
			m.created_at
		FROM ai_buddy.messages AS m
		JOIN ai_buddy.conversations AS c
			ON c.id = m.conversation_id
		WHERE c.id = $1 AND c.owner_id = $2
		ORDER BY m.id DESC
		LIMIT $3
	`

	rows, err := r.pool.Query(
		ctx, query,
		conversationID, ownerID, chat.MaxHistoryMessages,
	)
	if err != nil {
		return nil, fmt.Errorf("query recent messages: %w", err)
	}
	defer rows.Close()

	messages := make([]chat.Message, 0, chat.MaxHistoryMessages)

	for rows.Next() {
		var message chat.Message

		if err := rows.Scan(
			&message.ID,
			&message.ConversationID,
			&message.Role,
			&message.Content,
			&message.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan recent message: %w", err)
		}

		messages = append(messages, message)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read recent messages: %w", err)
	}

	slices.Reverse(messages)

	return messages, nil
}

func (r *ConversationRepository) SaveExchange(
	ctx context.Context,
	conversationID, ownerID string,
	userMessage, assistantMessage string,
) error {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin save exchange: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	const updateConversation = `
		UPDATE ai_buddy.conversations
		SET updated_at = now()
		WHERE id = $1 AND owner_id = $2
	`

	tag, err := tx.Exec(
		ctx, updateConversation, conversationID, ownerID,
	)
	if err != nil {
		return fmt.Errorf("update conversation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return apperr.ErrNotFound
	}

	const insertMessage = `
		INSERT INTO ai_buddy.messages (
			conversation_id, role, content
		)
		VALUES ($1, $2, $3)
	`

	messages := []struct {
		role    string
		content string
	}{
		{role: "user", content: userMessage},
		{role: "assistant", content: assistantMessage},
	}

	for _, message := range messages {
		_, err := tx.Exec(
			ctx, insertMessage,
			conversationID, message.role, message.content,
		)
		if err != nil {
			return fmt.Errorf(
				"insert %s message: %w", message.role, err,
			)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit save exchange: %w", err)
	}

	return nil
}

func (r *ConversationRepository) ListConversations(
	ctx context.Context,
	ownerID string,
) ([]chat.Conversation, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	const query = `
		SELECT id::text, owner_id, created_at, updated_at
		FROM ai_buddy.conversations
		WHERE owner_id = $1
		ORDER BY updated_at DESC, id DESC
		LIMIT $2
	`

	rows, err := r.pool.Query(
		ctx, query, ownerID, chat.MaxListedConversations,
	)
	if err != nil {
		return nil, fmt.Errorf("query conversations: %w", err)
	}
	defer rows.Close()

	conversations := make(
		[]chat.Conversation, 0, chat.MaxListedConversations,
	)

	for rows.Next() {
		var conversation chat.Conversation

		if err := rows.Scan(
			&conversation.ID,
			&conversation.OwnerID,
			&conversation.CreatedAt,
			&conversation.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan conversation: %w", err)
		}

		conversations = append(conversations, conversation)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read conversations: %w", err)
	}

	return conversations, nil
}
