package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
)

type UserRepository interface {
	FindAccount(ctx context.Context, login string) (Account, error)
	FindUser(ctx context.Context, id string) (User, error)
}

type SessionRepository interface {
	SaveSession(ctx context.Context, session Session) error
	FindSession(ctx context.Context, tokenHash [32]byte) (Session, error)
	DeleteSession(ctx context.Context, tokenHash [32]byte) error
}

type Service struct {
	userRepository    UserRepository
	sessionRepository SessionRepository
	sessionTTL        time.Duration
	now               func() time.Time
}

func NewService(
	userRepo UserRepository,
	sessionRepo SessionRepository,
	sessionTTL time.Duration,
) (*Service, error) {
	if sessionTTL < time.Millisecond {
		return nil, fmt.Errorf(
			"session TTL must be at least 1ms: %w",
			apperr.ErrInvalidArgument,
		)
	}

	return &Service{
		userRepository:    userRepo,
		sessionRepository: sessionRepo,
		sessionTTL:        sessionTTL,
		now:               time.Now,
	}, nil
}

type LoginResult struct {
	AccessToken string
	ExpiresAt   time.Time
	User        User
}

func (s *Service) Login(ctx context.Context, login string, password string) (LoginResult, error) {
	login = strings.TrimSpace(login)

	if login == "" || len(login) > 128 ||
		password == "" || len(password) > 1024 {
		return LoginResult{}, apperr.ErrInvalidArgument
	}

	account, err := s.userRepository.FindAccount(ctx, login)
	missing := errors.Is(err, apperr.ErrNotFound)

	if err != nil && !missing {
		return LoginResult{}, fmt.Errorf("find login account: %w", err)
	}

	// Даже для неизвестного логина выполняем такое же дорогое вычисление.
	// В этом случае account содержит нулевые значения.
	derived, err := derivePassword(password, account.PasswordSalt[:])
	if err != nil {
		return LoginResult{}, err
	}

	matches := subtle.ConstantTimeCompare(
		derived,
		account.PasswordHash[:],
	)

	if err := ctx.Err(); err != nil {
		return LoginResult{}, err
	}

	if missing || matches != 1 {
		return LoginResult{}, apperr.ErrUnauthorized
	}

	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return LoginResult{}, fmt.Errorf("generate session token: %w", err)
	}

	token := base64.RawURLEncoding.EncodeToString(secret[:])
	expiresAt := s.now().
		Add(s.sessionTTL).
		UTC().
		Truncate(time.Millisecond)

	session := Session{
		TokenHash: sha256.Sum256([]byte(token)),
		UserID:    account.User.ID,
		ExpiresAt: expiresAt,
	}

	if err := s.sessionRepository.SaveSession(ctx, session); err != nil {
		return LoginResult{}, fmt.Errorf("save login session: %w", err)
	}

	return LoginResult{
		AccessToken: token,
		ExpiresAt:   expiresAt,
		User:        account.User,
	}, nil
}

// Authenticate проверяет сессию и заново читает пользователя, чтобы изменения
// роли или команды учитывались без перевыпуска сессии. Срок сессии не продлевается.
func (s *Service) Authenticate(ctx context.Context, token string) (User, error) {
	tokenHash, err := sessionTokenHash(token)
	if err != nil {
		return User{}, err
	}

	session, err := s.sessionRepository.FindSession(ctx, tokenHash)
	if errors.Is(err, apperr.ErrNotFound) {
		return User{}, apperr.ErrUnauthorized
	}
	if err != nil {
		return User{}, fmt.Errorf("find authentication session: %w", err)
	}

	if !s.now().Before(session.ExpiresAt) {
		return User{}, apperr.ErrUnauthorized
	}

	user, err := s.userRepository.FindUser(ctx, session.UserID)
	if errors.Is(err, apperr.ErrNotFound) {
		return User{}, apperr.ErrUnauthorized
	}
	if err != nil {
		return User{}, fmt.Errorf("find authenticated user: %w", err)
	}

	return user, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	tokenHash, err := sessionTokenHash(token)
	if err != nil {
		return err
	}

	if err := s.sessionRepository.DeleteSession(ctx, tokenHash); err != nil {
		return fmt.Errorf("delete authentication session: %w", err)
	}

	return nil
}

func sessionTokenHash(token string) ([32]byte, error) {
	// 32 байта в base64url без padding занимают 43 символа.
	if len(token) != 43 {
		return [32]byte{}, apperr.ErrUnauthorized
	}

	decoded, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(decoded) != 32 {
		return [32]byte{}, apperr.ErrUnauthorized
	}

	return sha256.Sum256([]byte(token)), nil
}
