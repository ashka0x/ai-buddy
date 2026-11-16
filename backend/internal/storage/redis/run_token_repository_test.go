package redis

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	goredis "github.com/redis/go-redis/v9"
)

// Hook перехватывает команды до сети: проверяем сформированную команду,
// но не выдаём это за интеграционный тест Redis.
type runTokenCommandHook struct {
	process func(context.Context, goredis.Cmder) error
}

func (h runTokenCommandHook) DialHook(next goredis.DialHook) goredis.DialHook       { return next }
func (h runTokenCommandHook) ProcessHook(_ goredis.ProcessHook) goredis.ProcessHook { return h.process }
func (h runTokenCommandHook) ProcessPipelineHook(next goredis.ProcessPipelineHook) goredis.ProcessPipelineHook {
	return next
}

func runTokenRepoFixture(t *testing.T, hook func(context.Context, goredis.Cmder) error) *RunTokenRepository {
	t.Helper()
	client := goredis.NewClient(&goredis.Options{Addr: "unused.invalid:6379", MaxRetries: -1})
	client.AddHook(runTokenCommandHook{process: hook})
	t.Cleanup(func() { _ = client.Close() })
	return NewRunTokenRepository(client, time.Second)
}
func runTokenRecordFixture() auth.RunToken {
	return auth.RunToken{
		TokenHash: sha256.Sum256([]byte("synthetic-run-token")),
		Scope:     auth.RunScope{UserID: "u-1", ConversationID: "conversation-1", RequestID: "11111111-1111-4111-8111-111111111111", AllowedTools: []string{"get_current_user"}},
		ExpiresAt: time.Now().Add(180 * time.Second).UTC().Truncate(time.Millisecond),
	}
}
func runTokenJSONFixture(t *testing.T, token auth.RunToken) string {
	t.Helper()
	// Независимо задаём ожидаемый wire-формат, без внутреннего DTO реализации.
	data, err := json.Marshal(map[string]any{
		"user_id": token.Scope.UserID, "conversation_id": token.Scope.ConversationID,
		"request_id": token.Scope.RequestID, "allowed_tools": token.Scope.AllowedTools,
		"expires_at": token.ExpiresAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRunTokenRepositoryAtomicExpiryAndPrefix(t *testing.T) {
	token := runTokenRecordFixture()
	calls := 0
	repo := runTokenRepoFixture(t, func(ctx context.Context, cmd goredis.Cmder) error {
		calls++
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > time.Second {
			t.Fatal("query timeout missing")
		}
		args := cmd.Args()
		if len(args) != 6 || args[0] != "set" || args[1] != "run_token:"+hex.EncodeToString(token.TokenHash[:]) {
			t.Fatalf("incorrect atomic SET: %v", args)
		}
		value, ok := args[2].([]byte)
		if !ok {
			t.Fatal("expected JSON bytes")
		}
		var record map[string]any
		if err := json.Unmarshal(value, &record); err != nil {
			t.Fatal(err)
		}
		if record["user_id"] != "u-1" || record["conversation_id"] != "conversation-1" || record["request_id"] != token.Scope.RequestID {
			t.Fatal("scope missing from Redis value")
		}
		tools, ok := record["allowed_tools"].([]any)
		if !ok || len(tools) != 1 || tools[0] != "get_current_user" {
			t.Fatal("tool scope missing")
		}
		if _, ok := record["token_hash"]; ok {
			t.Fatal("hash belongs in key only")
		}
		switch args[3] {
		case "pxat":
			if args[4] != token.ExpiresAt.UnixMilli() {
				t.Fatal("wrong absolute expiry")
			}
		case "exat":
			if args[4] != token.ExpiresAt.Unix() {
				t.Fatal("wrong absolute expiry")
			}
		default:
			t.Fatal("expected absolute expiry in same SET command")
		}
		if args[5] != "NX" {
			t.Fatal("existing token could be overwritten")
		}
		cmd.(*goredis.StatusCmd).SetVal("OK")
		return nil
	})
	if err := repo.SaveRunToken(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("token and expiry must use one command")
	}
}

func TestRunTokenRepositoryRejectsExpiredBeforeWrite(t *testing.T) {
	repo := runTokenRepoFixture(t, func(context.Context, goredis.Cmder) error { t.Fatal("expired token sent to Redis"); return nil })
	for _, expiry := range []time.Time{{}, time.Now().Add(-time.Second)} {
		token := runTokenRecordFixture()
		token.ExpiresAt = expiry
		if err := repo.SaveRunToken(context.Background(), token); !errors.Is(err, apperr.ErrInvalidArgument) {
			t.Fatal(err)
		}
	}
}

func TestRunTokenRepositorySaveErrors(t *testing.T) {
	for _, tc := range []struct {
		name           string
		returned, want error
	}{
		{"already_exists", goredis.Nil, apperr.ErrConflict},
		{"unavailable", errors.New("synthetic connection failure"), apperr.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := runTokenRepoFixture(t, func(context.Context, goredis.Cmder) error { return tc.returned })
			if err := repo.SaveRunToken(context.Background(), runTokenRecordFixture()); !errors.Is(err, tc.want) {
				t.Fatal(err)
			}
		})
	}
}

func TestRunTokenRepositoryFind(t *testing.T) {
	token := runTokenRecordFixture()
	calls := 0
	repo := runTokenRepoFixture(t, func(_ context.Context, cmd goredis.Cmder) error {
		calls++
		args := cmd.Args()
		if len(args) != 2 || args[0] != "get" || !strings.HasPrefix(fmt.Sprint(args[1]), "run_token:") {
			t.Fatal("read must use GET without TTL refresh")
		}
		cmd.(*goredis.StringCmd).SetVal(runTokenJSONFixture(t, token))
		return nil
	})
	got, err := repo.FindRunToken(context.Background(), token.TokenHash)
	if err != nil || got.TokenHash != token.TokenHash || got.Scope.UserID != "u-1" || got.Scope.ConversationID != "conversation-1" || !got.ExpiresAt.Equal(token.ExpiresAt) {
		t.Fatalf("scope round-trip failed: %v", err)
	}
	if calls != 1 {
		t.Fatal("read performed extra commands")
	}
}

func TestRunTokenRepositoryFindErrors(t *testing.T) {
	expired := runTokenRecordFixture()
	expired.ExpiresAt = time.Now().Add(-time.Second)
	for _, tc := range []struct {
		name, value    string
		returned, want error
	}{
		{name: "not_found", returned: goredis.Nil, want: apperr.ErrNotFound},
		{name: "unavailable", returned: errors.New("synthetic connection failure"), want: apperr.ErrUnavailable},
		{name: "invalid_json", value: "{"},
		{name: "missing_expiry", value: `{"user_id":"u-1"}`},
		{name: "expired", value: runTokenJSONFixture(t, expired), want: apperr.ErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := runTokenRepoFixture(t, func(_ context.Context, cmd goredis.Cmder) error {
				if tc.returned != nil {
					return tc.returned
				}
				cmd.(*goredis.StringCmd).SetVal(tc.value)
				return nil
			})
			got, err := repo.FindRunToken(context.Background(), expired.TokenHash)
			if err == nil || got.Scope.UserID != "" {
				t.Fatal("invalid record accepted")
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatal(err)
			}
		})
	}
}

func TestRunTokenRepositoryRevoke(t *testing.T) {
	token := runTokenRecordFixture()
	repo := runTokenRepoFixture(t, func(_ context.Context, cmd goredis.Cmder) error {
		args := cmd.Args()
		if len(args) != 2 || args[0] != "del" || args[1] != runTokenKey(token.TokenHash) {
			t.Fatal("incorrect revoke command")
		}
		cmd.(*goredis.IntCmd).SetVal(0)
		return nil
	})
	if err := repo.DeleteRunToken(context.Background(), token.TokenHash); err != nil {
		t.Fatal("missing key must not fail revocation")
	}
	repo = runTokenRepoFixture(t, func(context.Context, goredis.Cmder) error { return errors.New("synthetic connection failure") })
	if err := repo.DeleteRunToken(context.Background(), token.TokenHash); !errors.Is(err, apperr.ErrUnavailable) {
		t.Fatal(err)
	}
}
