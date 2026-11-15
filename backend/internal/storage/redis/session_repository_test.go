package redis

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	goredis "github.com/redis/go-redis/v9"
)

func sessionRepoFixture(t *testing.T, hook func(context.Context, goredis.Cmder) error) *SessionRepository {
	t.Helper()
	client := goredis.NewClient(&goredis.Options{Addr: "unused.invalid:6379", MaxRetries: -1})
	client.AddHook(runTokenCommandHook{process: hook})
	t.Cleanup(func() { _ = client.Close() })
	return NewSessionRepository(client, time.Second)
}

func TestSessionRepositoryAtomicExpiry(t *testing.T) {
	session := auth.Session{
		TokenHash: sha256.Sum256([]byte("synthetic-session")),
		UserID:    "u-1", ExpiresAt: time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond),
	}
	calls := 0
	repo := sessionRepoFixture(t, func(ctx context.Context, cmd goredis.Cmder) error {
		calls++
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > time.Second {
			t.Fatal("query timeout missing")
		}
		args := cmd.Args()
		if len(args) != 6 || args[0] != "set" || args[1] != "session:"+hex.EncodeToString(session.TokenHash[:]) || args[5] != "NX" {
			t.Fatalf("expected atomic session SET with NX: %v", args)
		}
		var record struct {
			UserID    string    `json:"user_id"`
			ExpiresAt time.Time `json:"expires_at"`
		}
		if err := json.Unmarshal(args[2].([]byte), &record); err != nil || record.UserID != session.UserID || !record.ExpiresAt.Equal(session.ExpiresAt) {
			t.Fatal("session identity or expiry lost")
		}
		switch args[3] {
		case "pxat":
			if args[4] != session.ExpiresAt.UnixMilli() {
				t.Fatal("incorrect expiry")
			}
		case "exat":
			if args[4] != session.ExpiresAt.Unix() {
				t.Fatal("incorrect expiry")
			}
		default:
			t.Fatal("expiry must be part of SET")
		}
		cmd.(*goredis.StatusCmd).SetVal("OK")
		return nil
	})
	if err := repo.SaveSession(context.Background(), session); err != nil || calls != 1 {
		t.Fatalf("save: calls=%d err=%v", calls, err)
	}
	for _, invalid := range []auth.Session{
		{UserID: "u-1", ExpiresAt: time.Now().Add(-time.Second)},
		{UserID: "u-1"},
		{UserID: " ", ExpiresAt: session.ExpiresAt},
	} {
		if err := repo.SaveSession(context.Background(), invalid); !errors.Is(err, apperr.ErrInvalidArgument) {
			t.Fatal("invalid session accepted", err)
		}
	}
	if calls != 1 {
		t.Fatal("invalid session sent to Redis")
	}
}

func TestSessionRepositoryErrorsAndReadWithoutRenewal(t *testing.T) {
	expiry := time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
	validJSON := func(user string, at time.Time) string {
		data, err := json.Marshal(map[string]any{"user_id": user, "expires_at": at})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	hash := sha256.Sum256([]byte("synthetic-session"))
	for _, tc := range []struct {
		name, value   string
		failure, want error
	}{
		{name: "valid", value: validJSON("u-1", expiry)},
		{name: "missing", failure: goredis.Nil, want: apperr.ErrNotFound},
		{name: "unavailable", failure: errors.New("synthetic outage"), want: apperr.ErrUnavailable},
		{name: "expired", value: validJSON("u-1", time.Now().Add(-time.Second)), want: apperr.ErrNotFound},
		{name: "corrupt JSON", value: "{"},
		{name: "missing user", value: validJSON("", expiry)},
		{name: "missing expiry", value: `{"user_id":"u-1"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			repo := sessionRepoFixture(t, func(_ context.Context, cmd goredis.Cmder) error {
				calls++
				args := cmd.Args()
				if len(args) != 2 || args[0] != "get" || args[1] != "session:"+hex.EncodeToString(hash[:]) {
					t.Fatal("read must only GET its session, without renewing TTL")
				}
				if tc.failure != nil {
					return tc.failure
				}
				cmd.(*goredis.StringCmd).SetVal(tc.value)
				return nil
			})
			got, err := repo.FindSession(context.Background(), hash)
			if calls != 1 {
				t.Fatal("unexpected Redis command count")
			}
			if tc.name == "valid" {
				if err != nil || got.UserID != "u-1" || got.TokenHash != hash || !got.ExpiresAt.Equal(expiry) {
					t.Fatalf("session not restored: %+v, %v", got, err)
				}
			} else if err == nil || got.UserID != "" || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("invalid read result: %+v, %v", got, err)
			}
		})
	}
	for _, tc := range []struct{ failure, want error }{
		{goredis.Nil, apperr.ErrConflict},
		{errors.New("synthetic outage"), apperr.ErrUnavailable},
	} {
		repo := sessionRepoFixture(t, func(context.Context, goredis.Cmder) error { return tc.failure })
		if err := repo.SaveSession(context.Background(), auth.Session{UserID: "u-1", ExpiresAt: expiry}); !errors.Is(err, tc.want) {
			t.Fatal("incorrect save error", err)
		}
	}
}

func TestSessionRepositoryDeleteIsIdempotentAndReportsOutage(t *testing.T) {
	hash := sha256.Sum256([]byte("synthetic-session"))
	for _, failure := range []error{nil, errors.New("synthetic outage")} {
		repo := sessionRepoFixture(t, func(_ context.Context, cmd goredis.Cmder) error {
			args := cmd.Args()
			if len(args) != 2 || args[0] != "del" || args[1] != "session:"+hex.EncodeToString(hash[:]) {
				t.Fatal("wrong session deleted")
			}
			if failure != nil {
				return failure
			}
			cmd.(*goredis.IntCmd).SetVal(0)
			return nil
		})
		err := repo.DeleteSession(context.Background(), hash)
		if (failure == nil && err != nil) || (failure != nil && !errors.Is(err, apperr.ErrUnavailable)) {
			t.Fatal("incorrect delete error", err)
		}
	}
}
