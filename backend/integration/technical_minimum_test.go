//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/google/uuid"
)

// Требует запущенных Go, Python agent, PostgreSQL, Redis и миграций 000001–000003.
// TEST_TECHNICAL_MINIMUM=1 включает запросы; нужны две разные тестовые учётки.
// Созданные диалоги остаются в их истории. Тест не доказывает сам факт MCP-вызова:
// идентификатор может быть взят агентом из user context, а не get_current_user.
func TestTechnicalMinimumHTTP(t *testing.T) {
	if os.Getenv("TEST_TECHNICAL_MINIMUM") != "1" {
		t.Skip("set TEST_TECHNICAL_MINIMUM=1 to test running services")
	}
	require := func(name string) string {
		t.Helper()
		value := os.Getenv(name)
		if strings.TrimSpace(value) == "" {
			t.Fatalf("%s is required", name)
		}
		return value
	}
	baseURL := os.Getenv("TEST_BACKEND_URL")
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		t.Fatal("TEST_BACKEND_URL must be an HTTP(S) URL without credentials, query or fragment")
	}
	api := technicalClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		http: &http.Client{
			Timeout:       135 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	credentials := []struct{ login, password string }{
		{require("TEST_LOGIN_1"), require("TEST_PASSWORD_1")},
		{require("TEST_LOGIN_2"), require("TEST_PASSWORD_2")},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := api.request(ctx, "GET", "/api/auth/me", "", nil, nil, 401); err != nil {
		t.Fatal(err)
	}
	people := make([]technicalParticipant, 2)
	for i, credential := range credentials {
		var login struct {
			AccessToken string    `json:"access_token"`
			TokenType   string    `json:"token_type"`
			User        auth.User `json:"user"`
		}
		if err := api.request(ctx, "POST", "/api/auth/login", "", map[string]string{"login": credential.login, "password": credential.password}, &login, 200); err != nil {
			t.Fatal(err)
		}
		if login.AccessToken == "" || login.TokenType != "Bearer" || login.User.ID == "" {
			t.Fatal("login returned incomplete authentication data")
		}
		p := &people[i]
		p.token, p.user = login.AccessToken, login.User
		t.Cleanup(func() {
			if p.token == "" {
				return
			}
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := api.request(cleanup, "POST", "/api/auth/logout", p.token, nil, nil, 204); err != nil {
				t.Log("test session cleanup failed")
			}
		})
		var me auth.User
		if err := api.request(ctx, "GET", "/api/auth/me", p.token, nil, &me, 200); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(me, p.user) {
			t.Fatal("session resolved to another user")
		}
		if err := api.request(ctx, "POST", "/mcp", p.token, map[string]any{}, nil, 401); err != nil {
			t.Fatal(err)
		}
		var conversation struct {
			ID string `json:"id"`
		}
		if err := api.request(ctx, "POST", "/api/conversations", p.token, nil, &conversation, 201); err != nil {
			t.Fatal(err)
		}
		if uuid.Validate(conversation.ID) != nil {
			t.Fatal("conversation ID is not a UUID")
		}
		p.conversation = conversation.ID
	}
	if people[0].user.ID == people[1].user.ID {
		t.Fatal("test requires two different users")
	}
	for i := range people {
		p, other := &people[i], &people[1-i]
		path := "/api/conversations/" + other.conversation + "/messages"
		if err := api.request(ctx, "GET", path, p.token, nil, nil, 404); err != nil {
			t.Fatal(err)
		}
		if err := api.request(ctx, "POST", path, p.token, map[string]string{"message": "Назови мой идентификатор; действий не создавай."}, nil, 404); err != nil {
			t.Fatal(err)
		}
	}

	const message = "Вызови get_current_user и верни точное значение моего user.id. Бизнес-действий не создавай."
	var wg sync.WaitGroup
	for i := range people {
		wg.Add(1)
		go func(p *technicalParticipant) {
			defer wg.Done()
			p.err = api.request(ctx, "POST", "/api/conversations/"+p.conversation+"/messages", p.token, map[string]string{"message": message}, &p.reply, 200)
		}(&people[i])
	}
	wg.Wait()
	for i := range people {
		p := &people[i]
		if p.err != nil {
			t.Fatal(p.err)
		}
		if p.reply.Error != nil {
			t.Fatalf("agent returned controlled error %q", p.reply.Error.Code)
		}
		if uuid.Validate(p.reply.RequestID) != nil || p.reply.Sources == nil || !strings.Contains(p.reply.Reply, p.user.ID) {
			t.Fatal("agent did not return a complete identity response")
		}
		var history struct {
			Messages []struct {
				Role      string                  `json:"role"`
				Content   string                  `json:"content"`
				RequestID *string                 `json:"request_id"`
				Sources   []agentclient.Source    `json:"sources"`
				Error     *agentclient.AgentError `json:"error"`
			} `json:"messages"`
		}
		if err := api.request(ctx, "GET", "/api/conversations/"+p.conversation+"/messages", p.token, nil, &history, 200); err != nil {
			t.Fatal(err)
		}
		if len(history.Messages) != 2 {
			t.Fatal("new conversation does not contain exactly one saved exchange")
		}
		question, reply := history.Messages[0], history.Messages[1]
		if question.Role != "user" || question.Content != message || reply.Role != "assistant" || reply.Content != p.reply.Reply || reply.RequestID == nil || *reply.RequestID != p.reply.RequestID || !reflect.DeepEqual(reply.Sources, p.reply.Sources) || reply.Error != nil {
			t.Fatal("saved exchange does not match the agent response")
		}
	}
	if people[0].reply.RequestID == people[1].reply.RequestID {
		t.Fatal("parallel requests reused a request ID")
	}
	for i := range people {
		p := &people[i]
		if err := api.request(ctx, "POST", "/api/auth/logout", p.token, nil, nil, 204); err != nil {
			t.Fatal(err)
		}
		if err := api.request(ctx, "GET", "/api/auth/me", p.token, nil, nil, 401); err != nil {
			t.Fatal(err)
		}
		p.token = ""
		if i == 0 {
			var me auth.User
			if err := api.request(ctx, "GET", "/api/auth/me", people[1].token, nil, &me, 200); err != nil {
				t.Fatal(err)
			}
			if me.ID != people[1].user.ID {
				t.Fatal("logout affected another user's session")
			}
		}
	}
}

type technicalParticipant struct {
	token, conversation string
	user                auth.User
	reply               struct {
		RequestID string                  `json:"request_id"`
		Reply     string                  `json:"reply"`
		Sources   []agentclient.Source    `json:"sources"`
		Error     *agentclient.AgentError `json:"error"`
	}
	err error
}

type technicalClient struct {
	baseURL string
	http    *http.Client
}

func (c technicalClient) request(ctx context.Context, method, path, token string, input, output any, wantStatus int) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return errors.New("encode smoke-test request")
		}
		body = bytes.NewReader(data)
	}
	r, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return errors.New("create smoke-test request")
	}
	r.Header.Set("Accept", "application/json")
	if input != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := c.http.Do(r)
	if err != nil {
		return fmt.Errorf("%s %s: HTTP request failed", method, path)
	}
	defer response.Body.Close()
	// Тело ответа не включаем в диагностику: login содержит токен сессии.
	if response.StatusCode != wantStatus {
		return fmt.Errorf("%s %s: HTTP %d, want %d", method, path, response.StatusCode, wantStatus)
	}
	if output == nil {
		return nil
	}
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(data) > limit {
		return errors.New("read smoke-test response")
	}
	if err := json.Unmarshal(data, output); err != nil {
		return errors.New("invalid JSON in smoke-test response")
	}
	return nil
}
