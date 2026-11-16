package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type UserRepository struct {
	pool         *pgxpool.Pool
	queryTimeout time.Duration
}

func NewAccountRepository(pool *pgxpool.Pool, queryTimeout time.Duration) *UserRepository {
	return &UserRepository{
		pool:         pool,
		queryTimeout: queryTimeout,
	}
}

func (r *UserRepository) FindAccount(ctx context.Context, login string) (auth.Account, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	const query = `
		SELECT id, role, team_id, login, password_salt, password_hash
		FROM ai_buddy.users
		WHERE login = $1
	`

	var account auth.Account
	var salt, hash []byte

	err := r.pool.QueryRow(ctx, query, login).Scan(
		&account.User.ID,
		&account.User.Role,
		&account.User.TeamID,
		&account.Login,
		&salt,
		&hash,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.Account{}, apperr.ErrNotFound
		}
		return auth.Account{}, fmt.Errorf("find account: %w", err)
	}

	if len(salt) != len(account.PasswordSalt) ||
		len(hash) != len(account.PasswordHash) {
		return auth.Account{}, errors.New("invalid stored credentials format")
	}

	copy(account.PasswordSalt[:], salt)
	copy(account.PasswordHash[:], hash)

	return account, nil
}

func (r *UserRepository) FindUser(ctx context.Context, id string) (auth.User, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	const query = `
		SELECT id, role, team_id
		FROM ai_buddy.users
		WHERE id = $1
	`

	var user auth.User
	err := r.pool.QueryRow(ctx, query, id).Scan(
		&user.ID,
		&user.Role,
		&user.TeamID,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.User{}, apperr.ErrNotFound
		}
		return auth.User{}, fmt.Errorf("find user: %w", err)
	}

	return user, nil
}
