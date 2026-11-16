package redis

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	goredis "github.com/redis/go-redis/v9"
)

// RunTokenRepository хранит полномочия агента отдельно от пользовательских сессий.
// Срок истечения задаётся при записи; чтение токена его не продлевает.
type RunTokenRepository struct {
	client       *goredis.Client
	queryTimeout time.Duration
}

var _ auth.RunTokenRepository = (*RunTokenRepository)(nil)

func NewRunTokenRepository(
	client *goredis.Client,
	queryTimeout time.Duration,
) *RunTokenRepository {
	return &RunTokenRepository{
		client:       client,
		queryTimeout: queryTimeout,
	}
}

type runTokenRecord struct {
	UserID            string    `json:"user_id"`
	ConversationID    string    `json:"conversation_id"`
	RequestID         string    `json:"request_id"`
	AllowedTools      []string  `json:"allowed_tools"`
	ConfirmedActionID string    `json:"confirmed_action_id,omitempty"`
	ExpiresAt         time.Time `json:"expires_at"`
}

func runTokenKey(hash [32]byte) string {
	return "run_token:" + hex.EncodeToString(hash[:])
}

func (r *RunTokenRepository) SaveRunToken(ctx context.Context, token auth.RunToken) error {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	record := runTokenRecord{
		UserID:            token.Scope.UserID,
		ConversationID:    token.Scope.ConversationID,
		RequestID:         token.Scope.RequestID,
		AllowedTools:      token.Scope.AllowedTools,
		ConfirmedActionID: token.Scope.ConfirmedActionID,
		ExpiresAt:         token.ExpiresAt.UTC().Truncate(time.Millisecond),
	}

	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode run token: %w", err)
	}

	if !record.ExpiresAt.After(time.Now()) {
		return apperr.ErrInvalidArgument
	}

	err = r.client.SetArgs(
		ctx,
		runTokenKey(token.TokenHash),
		data,
		goredis.SetArgs{
			Mode:     "NX",
			ExpireAt: record.ExpiresAt,
		},
	).Err()

	if errors.Is(err, goredis.Nil) {
		return apperr.ErrConflict
	}
	if err != nil {
		return fmt.Errorf(
			"save run token: %w: %w",
			apperr.ErrUnavailable, err,
		)
	}

	return nil
}

func (r *RunTokenRepository) FindRunToken(
	ctx context.Context,
	hash [32]byte,
) (auth.RunToken, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	data, err := r.client.Get(ctx, runTokenKey(hash)).Bytes()
	if errors.Is(err, goredis.Nil) {
		return auth.RunToken{}, apperr.ErrNotFound
	}
	if err != nil {
		return auth.RunToken{}, fmt.Errorf(
			"find run token: %w: %w",
			apperr.ErrUnavailable, err,
		)
	}

	var record runTokenRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return auth.RunToken{}, fmt.Errorf("decode run token: %w", err)
	}

	if record.ExpiresAt.IsZero() {
		return auth.RunToken{}, errors.New("invalid stored run token expiry")
	}
	if !time.Now().Before(record.ExpiresAt) {
		return auth.RunToken{}, apperr.ErrNotFound
	}

	return auth.RunToken{
		TokenHash: hash,
		ExpiresAt: record.ExpiresAt,
		Scope: auth.RunScope{
			UserID:            record.UserID,
			ConversationID:    record.ConversationID,
			RequestID:         record.RequestID,
			AllowedTools:      record.AllowedTools,
			ConfirmedActionID: record.ConfirmedActionID,
		},
	}, nil
}

func (r *RunTokenRepository) DeleteRunToken(ctx context.Context, hash [32]byte) error {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	if err := r.client.Del(ctx, runTokenKey(hash)).Err(); err != nil {
		return fmt.Errorf(
			"delete run token: %w: %w",
			apperr.ErrUnavailable, err,
		)
	}

	return nil
}
