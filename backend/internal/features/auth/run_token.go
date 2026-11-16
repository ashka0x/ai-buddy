package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/google/uuid"
)

const RunTokenTTL = 180 * time.Second

// RunScope ограничивает доступ агента одним пользователем, диалогом, обращением
// и набором инструментов. Его задаёт Go после проверки доступа к диалогу.
type RunScope struct {
	UserID            string
	ConversationID    string
	RequestID         string
	AllowedTools      []string
	ConfirmedActionID string
}

type RunToken struct {
	TokenHash [32]byte
	Scope     RunScope
	ExpiresAt time.Time
}

type RunTokenRepository interface {
	SaveRunToken(context.Context, RunToken) error
	FindRunToken(context.Context, [32]byte) (RunToken, error)
	DeleteRunToken(context.Context, [32]byte) error
}

// RunTokenService выдаёт отдельный от пользовательской сессии токен для MCP.
// Токен действует 180 секунд без продления; вызывающий код должен отозвать его
// после обращения к агенту.
type RunTokenService struct {
	repo RunTokenRepository
	now  func() time.Time
}

func NewRunTokenService(repo RunTokenRepository) *RunTokenService {
	return &RunTokenService{
		repo: repo,
		now:  time.Now,
	}
}

func validateRunScope(scope RunScope) error {
	if strings.TrimSpace(scope.UserID) == "" ||
		strings.TrimSpace(scope.ConversationID) == "" {
		return apperr.ErrInvalidArgument
	}

	if _, err := uuid.Parse(scope.RequestID); err != nil {
		return apperr.ErrInvalidArgument
	}

	if len(scope.AllowedTools) == 0 {
		return apperr.ErrInvalidArgument
	}
	seen := make(map[string]bool)
	for _, tool := range scope.AllowedTools {
		if seen[tool] {
			return apperr.ErrInvalidArgument
		}
		seen[tool] = true
		switch tool {
		case "get_current_user", "prepare_action", "get_action":
		case "execute_action":
			if uuid.Validate(scope.ConfirmedActionID) != nil {
				return apperr.ErrInvalidArgument
			}
		default:
			return apperr.ErrInvalidArgument
		}
	}
	if scope.ConfirmedActionID != "" && (!seen["execute_action"] || seen["prepare_action"]) {
		return apperr.ErrInvalidArgument
	}

	return nil
}

func (s *RunTokenService) Issue(ctx context.Context, scope RunScope) (string, error) {
	if err := validateRunScope(scope); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", fmt.Errorf("generate run token: %w", err)
	}

	token := base64.RawURLEncoding.EncodeToString(secret[:])

	scope.AllowedTools = slices.Clone(scope.AllowedTools)

	record := RunToken{
		TokenHash: sha256.Sum256([]byte(token)),
		Scope:     scope,
		ExpiresAt: s.now().
			Add(RunTokenTTL).
			UTC().
			Truncate(time.Millisecond),
	}

	if err := s.repo.SaveRunToken(ctx, record); err != nil {
		return "", fmt.Errorf("save run token: %w", err)
	}

	return token, nil
}

func (s *RunTokenService) Authenticate(ctx context.Context, token string) (RunToken, error) {
	// Формат совпадает с сессией, но хранилища и Redis-ключи разделены.
	hash, err := sessionTokenHash(token)
	if err != nil {
		return RunToken{}, err
	}

	record, err := s.repo.FindRunToken(ctx, hash)
	if errors.Is(err, apperr.ErrNotFound) {
		return RunToken{}, apperr.ErrUnauthorized
	}
	if err != nil {
		return RunToken{}, fmt.Errorf("find run token: %w", err)
	}

	if !s.now().Before(record.ExpiresAt) {
		return RunToken{}, apperr.ErrUnauthorized
	}

	if record.TokenHash != hash ||
		validateRunScope(record.Scope) != nil {
		return RunToken{}, errors.New("invalid stored run token")
	}

	record.Scope.AllowedTools = slices.Clone(record.Scope.AllowedTools)

	return record, nil
}

func (s *RunTokenService) AuthorizeTool(
	ctx context.Context,
	token string,
	tool string,
) (RunToken, error) {
	record, err := s.Authenticate(ctx, token)
	if err != nil {
		return RunToken{}, err
	}

	if !slices.Contains(record.Scope.AllowedTools, tool) {
		return RunToken{}, apperr.ErrForbidden
	}

	return record, nil
}

func (s *RunTokenService) Revoke(ctx context.Context, token string) error {
	hash, err := sessionTokenHash(token)
	if err != nil {
		return err
	}

	if err := s.repo.DeleteRunToken(ctx, hash); err != nil {
		return fmt.Errorf("revoke run token: %w", err)
	}

	return nil
}
