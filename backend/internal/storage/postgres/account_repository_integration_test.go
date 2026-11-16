//go:build integration

package postgres

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/config"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/google/uuid"
)

func TestAccountRepositoryIntegration(t *testing.T) {
	if os.Getenv("TEST_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set TEST_POSTGRES_INTEGRATION=1 to test migrated PostgreSQL")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := NewPool(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	id := "test-account-" + uuid.NewString()
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := pool.Exec(cleanup, `DELETE FROM ai_buddy.users WHERE id = $1`, id); err != nil {
			t.Error(err)
		}
	})
	salt, hash, err := auth.HashPassword("synthetic-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO ai_buddy.users (id, login, role, password_salt, password_hash) VALUES ($1, $1, 'intern', $2, $3)`, id, salt[:], hash[:]); err != nil {
		t.Fatal(err)
	}
	repo := NewAccountRepository(pool, time.Second)
	account, err := repo.FindAccount(ctx, id)
	if err != nil || account.Login != id || account.User.ID != id || account.User.Role != "intern" || account.User.TeamID != nil || account.PasswordSalt != salt || account.PasswordHash != hash {
		t.Fatalf("account credentials or nullable team lost: %+v, %v", account.User, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE ai_buddy.users SET role = 'mentor', team_id = 'updated-team' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	user, err := repo.FindUser(ctx, id)
	if err != nil || user.ID != id || user.Role != "mentor" || user.TeamID == nil || *user.TeamID != "updated-team" {
		t.Fatalf("current user attributes not reloaded: %+v, %v", user, err)
	}
	if _, err := repo.FindAccount(ctx, id+"-missing"); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatal("missing account", err)
	}
	if _, err := repo.FindUser(ctx, id+"-missing"); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatal("missing user", err)
	}
	if _, err := repo.FindAccount(ctx, "' OR true --"); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatal("login was not treated as a literal value", err)
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if _, err := repo.FindAccount(cancelled, id); err == nil {
		t.Fatal("cancelled lookup succeeded")
	}
	if _, err := repo.FindUser(cancelled, id); err == nil {
		t.Fatal("cancelled lookup succeeded")
	}
}
