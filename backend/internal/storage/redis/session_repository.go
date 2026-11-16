package redis

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	goredis "github.com/redis/go-redis/v9"
)

type SessionRepository struct {
	client       *goredis.Client
	queryTimeout time.Duration
}

func NewSessionRepository(
	client *goredis.Client,
	queryTimeout time.Duration,
) *SessionRepository {
	return &SessionRepository{
		client:       client,
		queryTimeout: queryTimeout,
	}
}

// Формат записи Redis. Хеш токена уже находится в ключе.
type sessionRecord struct {
	UserID    string    `json:"user_id"`
	ExpiresAt time.Time `json:"expires_at"`
}

func sessionKey(tokenHash [32]byte) string {
	return "session:" + hex.EncodeToString(tokenHash[:])
}

// SaveSession создаёт запись и устанавливает абсолютный срок истечения одной
// командой Redis. NX не позволяет перезаписать существующую сессию при совпадении ключа.
func (r *SessionRepository) SaveSession(ctx context.Context, session auth.Session) error {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	record := sessionRecord{
		UserID:    session.UserID,
		ExpiresAt: session.ExpiresAt.UTC().Truncate(time.Millisecond),
	}

	if strings.TrimSpace(record.UserID) == "" {
		return fmt.Errorf("session user: %w", apperr.ErrInvalidArgument)
	}

	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode session: %w", err)
	}

	if !record.ExpiresAt.After(time.Now()) {
		return fmt.Errorf("session expiry: %w", apperr.ErrInvalidArgument)
	}

	err = r.client.SetArgs(ctx, sessionKey(session.TokenHash), data,
		goredis.SetArgs{
			Mode:     "NX",
			ExpireAt: record.ExpiresAt,
		},
	).Err()

	if errors.Is(err, goredis.Nil) {
		return fmt.Errorf("session already exists: %w", apperr.ErrConflict)
	}
	if err != nil {
		return fmt.Errorf(
			"save session: %w: %w",
			apperr.ErrUnavailable,
			err,
		)
	}

	return nil
}

func (r *SessionRepository) FindSession(ctx context.Context, tokenHash [32]byte) (auth.Session, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	data, err := r.client.Get(ctx, sessionKey(tokenHash)).Bytes()
	if errors.Is(err, goredis.Nil) {
		return auth.Session{}, apperr.ErrNotFound
	}
	if err != nil {
		return auth.Session{}, fmt.Errorf(
			"find session: %w: %w",
			apperr.ErrUnavailable,
			err,
		)
	}

	var record sessionRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return auth.Session{}, fmt.Errorf("decode session: %w", err)
	}

	if strings.TrimSpace(record.UserID) == "" || record.ExpiresAt.IsZero() {
		return auth.Session{}, errors.New("invalid stored session")
	}
	if !time.Now().Before(record.ExpiresAt) {
		return auth.Session{}, apperr.ErrNotFound
	}

	return auth.Session{
		TokenHash: tokenHash,
		UserID:    record.UserID,
		ExpiresAt: record.ExpiresAt,
	}, nil
}

func (r *SessionRepository) DeleteSession(ctx context.Context, tokenHash [32]byte) error {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	if err := r.client.Del(ctx, sessionKey(tokenHash)).Err(); err != nil {
		return fmt.Errorf(
			"delete session: %w: %w",
			apperr.ErrUnavailable,
			err,
		)
	}

	return nil
}
