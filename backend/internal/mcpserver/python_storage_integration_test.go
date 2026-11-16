//go:build integration

package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/config"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/ashka0x/ai-buddy/backend/internal/httpapi"
	"github.com/ashka0x/ai-buddy/backend/internal/storage/postgres"
	redistore "github.com/ashka0x/ai-buddy/backend/internal/storage/redis"
	"github.com/google/uuid"
)

// Uses the actual Python gateway, HTTP auth/MCP handlers and PostgreSQL/Redis.
// Does not run an LLM or the Python /chat endpoint.
func TestPythonMCPStorageIntegration(t *testing.T) {
	if os.Getenv("TEST_MCP_STORAGE_INTEGRATION") != "1" {
		t.Skip("set TEST_MCP_STORAGE_INTEGRATION=1 to test real PostgreSQL/Redis")
	}
	python := os.Getenv("MCP_PYTHON")
	if python == "" {
		t.Fatal("MCP_PYTHON is required")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	pool, err := postgres.NewPool(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	redis, err := redistore.NewClient(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = redis.Close() })
	accounts := postgres.NewAccountRepository(pool, cfg.PostgresQueryTimeout)
	sessions := redistore.NewSessionRepository(redis, cfg.RedisQueryTimeout)
	authService, err := auth.NewService(accounts, sessions, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	runRepo := redistore.NewRunTokenRepository(redis, cfg.RedisQueryTimeout)
	tokens := auth.NewRunTokenService(runRepo)
	conversations := postgres.NewConversationRepository(pool, cfg.PostgresQueryTimeout)
	server := httptest.NewServer(httpapi.NewRouter(authService, nil, NewHandler(tokens, accounts)))
	t.Cleanup(server.Close)

	var runTokens, sessionTokens []string
	var expected []map[string]any
	for _, team := range []string{"team-a", "team-b"} {
		id := "mcp-storage-" + uuid.NewString()
		t.Cleanup(func() {
			cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			if _, err := pool.Exec(cleanup, `DELETE FROM ai_buddy.conversations WHERE owner_id = $1`, id); err != nil {
				t.Error(err)
			}
			if _, err := pool.Exec(cleanup, `DELETE FROM ai_buddy.users WHERE id = $1`, id); err != nil {
				t.Error(err)
			}
		})
		salt, hash, err := auth.HashPassword("integration-password")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO ai_buddy.users (id, login, role, team_id, password_salt, password_hash) VALUES ($1, $1, 'intern', $2, $3, $4)`, id, team, salt[:], hash[:]); err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(map[string]string{"login": id, "password": "integration-password"})
		request, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/api/auth/login", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		var login struct {
			AccessToken string `json:"access_token"`
		}
		err = json.NewDecoder(response.Body).Decode(&login)
		_ = response.Body.Close()
		if err != nil || response.StatusCode != 200 || login.AccessToken == "" {
			t.Fatalf("login failed: status=%d err=%v", response.StatusCode, err)
		}
		sessionTokens = append(sessionTokens, login.AccessToken)
		t.Cleanup(func() {
			cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			if err := authService.Logout(cleanup, login.AccessToken); err != nil {
				t.Error(err)
			}
		})
		stored, err := sessions.FindSession(ctx, sha256.Sum256([]byte(login.AccessToken)))
		if err != nil || stored.UserID != id {
			t.Fatal("session was not stored for authenticated user", err)
		}
		conversation, err := conversations.CreateConversation(ctx, uuid.NewString(), stored.UserID)
		if err != nil {
			t.Fatal(err)
		}
		token, err := tokens.Issue(ctx, auth.RunScope{UserID: stored.UserID, ConversationID: conversation.ID, RequestID: uuid.NewString(), AllowedTools: []string{"get_current_user"}})
		if err != nil {
			t.Fatal(err)
		}
		runTokens = append(runTokens, token)
		t.Cleanup(func() {
			cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			if err := tokens.Revoke(cleanup, token); err != nil {
				t.Error(err)
			}
		})
		expected = append(expected, map[string]any{"id": id, "role": "intern", "team_id": team})
	}

	cmd := exec.CommandContext(ctx, python, "testdata/python_storage_client.py")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	encoder := json.NewEncoder(stdin)
	if err := encoder.Encode(map[string]any{"url": server.URL, "tokens": runTokens, "sessions": sessionTokens, "users": expected}); err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(stdout)
	phase := func(want string) {
		t.Helper()
		if !scanner.Scan() || scanner.Text() != want {
			t.Fatalf("Python gateway did not reach %s: %s", want, stderr.String())
		}
	}
	phase("ready")
	if err := tokens.Revoke(ctx, runTokens[0]); err != nil {
		t.Fatal(err)
	}
	if err := encoder.Encode(map[string]bool{"revoked": true}); err != nil {
		t.Fatal(err)
	}
	phase("passed")
	if err := cmd.Wait(); err != nil {
		t.Fatalf("Python gateway failed: %s", stderr.String())
	}
}
