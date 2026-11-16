//go:build integration

package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/config"
	"github.com/ashka0x/ai-buddy/backend/internal/corporate"
	"github.com/ashka0x/ai-buddy/backend/internal/features/actions"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/ashka0x/ai-buddy/backend/internal/features/chat"
	"github.com/ashka0x/ai-buddy/backend/internal/httpapi"
	"github.com/ashka0x/ai-buddy/backend/internal/storage/postgres"
	redistore "github.com/ashka0x/ai-buddy/backend/internal/storage/redis"
	"github.com/google/uuid"
)

// Проверяет настоящий Python /chat, DemoLLM и McpToolGateway с Go HTTP/MCP,
// PostgreSQL и Redis. Внешняя модель и ключ API не используются.
func TestLeaveScenarioIntegration(t *testing.T) {
	if os.Getenv("TEST_LEAVE_INTEGRATION") != "1" {
		t.Skip("set TEST_LEAVE_INTEGRATION=1")
	}
	python := os.Getenv("MCP_PYTHON")
	if !filepath.IsAbs(python) {
		t.Fatal("absolute MCP_PYTHON required")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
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
	tokens := auth.NewRunTokenService(redistore.NewRunTokenRepository(redis, cfg.RedisQueryTimeout))
	conversations := postgres.NewConversationRepository(pool, cfg.PostgresQueryTimeout)
	actionRepo := postgres.NewActionRepository(pool, cfg.PostgresQueryTimeout)
	actionService := actions.NewService(actionRepo, corporate.NewLeaveMock(pool, cfg.PostgresQueryTimeout), cfg.PostgresQueryTimeout)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	agentURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	agent, err := agentclient.New(agentURL, "leave-integration-service-token", 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	chatService, err := chat.NewService(conversations, agent, tokens, 30*time.Second, 3*time.Second, actionService)
	if err != nil {
		t.Fatal(err)
	}
	router := httpapi.NewRouter(authService, chatService, NewHandler(tokens, accounts, actionService), actionService)
	var toolCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp" && r.Method == "POST" {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			var rpc struct {
				Method string `json:"method"`
			}
			if json.Unmarshal(body, &rpc) == nil && rpc.Method == "tools/call" {
				toolCalls.Add(1)
			}
		}
		router.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	agentDir, err := filepath.Abs("../../../agent")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, python, "-m", "uvicorn", "app.api.main:app", "--host", "127.0.0.1", "--port", fmt.Sprint(port), "--log-level", "warning")
	cmd.Dir = agentDir
	// Переопределяем локальный dotenv; реальные ключи провайдера не используются.
	cmd.Env = append(os.Environ(), "BACKEND_MCP_URL="+server.URL+"/mcp", "AGENT_SERVICE_TOKEN=leave-integration-service-token", "LLM_PROVIDER=fake", "LLM_API_KEY=", "NO_PROXY=127.0.0.1,localhost")
	var pythonLog bytes.Buffer
	cmd.Stdout = &pythonLog
	cmd.Stderr = &pythonLog
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	ready := false
	for range 150 {
		response, err := http.Get(agentURL + "/health")
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == 200 {
				ready = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatal("Python did not start")
	}
	request := func(method, path, token, body string, want int) []byte {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		response, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != want {
			t.Fatalf("%s %s: HTTP %d, want %d: %s", method, path, response.StatusCode, want, data)
		}
		return data
	}
	var owners, logins []string
	for range 2 {
		id := "leave-test-" + uuid.NewString()
		owners = append(owners, id)
		salt, hash, err := auth.HashPassword("integration-password")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO ai_buddy.users(id,login,role,team_id,password_salt,password_hash) VALUES($1,$1,'intern','integration-team',$2,$3)`, id, salt[:], hash[:]); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			if _, err := pool.Exec(cleanup, `DELETE FROM ai_buddy.conversations WHERE owner_id=$1`, id); err != nil {
				t.Error(err)
			}
			if _, err := pool.Exec(cleanup, `DELETE FROM ai_buddy.users WHERE id=$1`, id); err != nil {
				t.Error(err)
			}
		})
		var login struct {
			Token string `json:"access_token"`
		}
		if err := json.Unmarshal(request("POST", "/api/auth/login", "", `{"login":"`+id+`","password":"integration-password"}`, 200), &login); err != nil || login.Token == "" {
			t.Fatal("login failed")
		}
		logins = append(logins, login.Token)
		t.Cleanup(func() { _ = authService.Logout(context.Background(), login.Token) })
	}
	var conversation struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(request("POST", "/api/conversations", logins[0], "", 201), &conversation); err != nil {
		t.Fatal(err)
	}
	messagePath := "/api/conversations/" + conversation.ID + "/messages"
	readReply := func(data []byte) agentclient.Response {
		t.Helper()
		var reply agentclient.Response
		if err := json.Unmarshal(data, &reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}
	identity := readReply(request("POST", messagePath, logins[0], `{"message":"Кто я?"}`, 200))
	if !strings.Contains(identity.Reply, "intern") || toolCalls.Load() != 1 {
		t.Fatalf("read-only MCP did not run: %+v, calls=%d", identity, toolCalls.Load())
	}
	question := readReply(request("POST", messagePath, logins[0], `{"message":"Хочу отгул"}`, 200))
	if len(question.Actions) != 0 || !strings.Contains(question.Reply, "YYYY-MM-DD") {
		t.Fatal("missing date did not produce clarification")
	}
	date := time.Now().Add(48 * time.Hour).Format(time.DateOnly)
	draft := readReply(request("POST", messagePath, logins[0], `{"message":"Хочу отгул на `+date+`"}`, 200))
	if len(draft.Actions) != 1 || draft.Actions[0].Status != "needs_confirmation" || draft.Actions[0].Args["date"] != date {
		t.Fatalf("invalid draft: %+v", draft)
	}
	id := draft.Actions[0].ID
	path := "/api/actions/" + id
	request("GET", path, logins[1], "", 404)
	request("POST", path+"/confirm", logins[1], "", 404)
	request("GET", "/api/conversations/"+conversation.ID+"/actions", logins[1], "", 404)
	request("POST", path+"/confirm", logins[0], `{"date":"2030-01-01"}`, 400)
	confirmed := readReply(request("POST", path+"/confirm", logins[0], "", 200))
	if len(confirmed.Actions) != 1 || confirmed.Actions[0].Status != "done" || confirmed.Actions[0].Result["status"] != "submitted" || confirmed.Actions[0].Result["date"] != date {
		t.Fatalf("invalid executed action: %+v", confirmed)
	}
	before := toolCalls.Load()
	repeat := readReply(request("POST", path+"/confirm", logins[0], "", 200))
	if len(repeat.Actions) != 1 || repeat.Actions[0].Status != "done" || toolCalls.Load() != before {
		t.Fatal("repeat confirm started another Python/MCP run")
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM ai_buddy.mock_leave_requests WHERE action_id=$1`, id).Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate/missing corporate request", err)
	}
	// Новый экземпляр сервиса читает сохранённый результат из БД.
	fresh := actions.NewService(postgres.NewActionRepository(pool, cfg.PostgresQueryTimeout), corporate.NewLeaveMock(pool, cfg.PostgresQueryTimeout), cfg.PostgresQueryTimeout)
	stored, err := fresh.GetOwned(ctx, auth.User{ID: owners[0], Role: "intern"}, id)
	if err != nil || stored.Status != actions.Done || !bytes.Contains(stored.Result, []byte("submitted")) {
		t.Fatal("result was not durable", err)
	}
	request("GET", path, logins[0], "", 200)
	cards := request("GET", "/api/conversations/"+conversation.ID+"/actions", logins[0], "", 200)
	if !bytes.Contains(cards, []byte("submitted")) {
		t.Fatal("cards did not restore result")
	}
	history := request("GET", messagePath, logins[0], "", 200)
	if !bytes.Contains(history, []byte("Заявка отправлена")) {
		t.Fatal("completed reply missing from history")
	}
	sse := request("POST", messagePath+"/stream", logins[0], `{"message":"Отгул на `+date+`"}`, 200)
	if !bytes.Contains(sse, []byte("event: final")) || !bytes.Contains(sse, []byte("needs_confirmation")) {
		t.Fatalf("SSE lost action: %s", sse)
	}
	for _, data := range [][]byte{cards, history, sse} {
		if bytes.Contains(data, []byte("run_token")) || bytes.Contains(data, []byte("leave-integration-service-token")) {
			t.Fatal("secret leaked")
		}
	}
	t.Logf("real Python JSON/SSE + MCP passed: %d tool calls; one durable submitted request", toolCalls.Load())
}
