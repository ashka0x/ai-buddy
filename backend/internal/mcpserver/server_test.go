package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Настоящие RunTokenService, MCP server и SDK client. Только хранилища подменены.
type mcpTestStore struct {
	mu               sync.Mutex
	records          map[[32]byte]auth.RunToken
	users            map[string]auth.User
	findErr, userErr error
	userReads        int
}

func (s *mcpTestStore) SaveRunToken(_ context.Context, r auth.RunToken) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records[r.TokenHash] = r
	return nil
}
func (s *mcpTestStore) FindRunToken(_ context.Context, h [32]byte) (auth.RunToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.findErr != nil {
		return auth.RunToken{}, s.findErr
	}
	r, ok := s.records[h]
	if !ok {
		return auth.RunToken{}, apperr.ErrNotFound
	}
	return r, nil
}
func (s *mcpTestStore) DeleteRunToken(_ context.Context, h [32]byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.records, h)
	return nil
}
func (s *mcpTestStore) FindUser(_ context.Context, id string) (auth.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.userReads++
	if s.userErr != nil {
		return auth.User{}, s.userErr
	}
	user, ok := s.users[id]
	if !ok {
		return auth.User{}, apperr.ErrNotFound
	}
	return user, nil
}
func newMCPFixture() (*auth.RunTokenService, *mcpTestStore, http.Handler) {
	teamA, teamB := "team-a", "team-b"
	store := &mcpTestStore{
		records: make(map[[32]byte]auth.RunToken),
		users: map[string]auth.User{
			"u-1": {ID: "u-1", Role: "intern", TeamID: &teamA},
			"u-2": {ID: "u-2", Role: "intern", TeamID: &teamB},
			"u-3": {ID: "u-3", Role: "mentor", TeamID: nil},
		},
	}
	tokens := auth.NewRunTokenService(store)
	return tokens, store, NewHandler(tokens, store)
}
func issueMCPToken(t *testing.T, tokens *auth.RunTokenService, userID string) string {
	t.Helper()
	token, err := tokens.Issue(context.Background(), auth.RunScope{
		UserID: userID, ConversationID: "conversation-" + userID, RequestID: uuid.NewString(), AllowedTools: []string{"get_current_user"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// HTTP-запросы SDK проходят через настоящий handler, без TCP-сокета.
// Каждый SDK-клиент имеет собственный неизменяемый Bearer.
type mcpInProcessTransport struct {
	handler    http.Handler
	token      string
	mu         sync.Mutex
	lastStatus int
	requests   int
	sessionIDs int
}

func (tr *mcpInProcessTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	incoming := req.Clone(req.Context())
	incoming.Header = req.Header.Clone()
	if tr.token != "" {
		incoming.Header.Set("Authorization", "Bearer "+tr.token)
	}
	recorder := httptest.NewRecorder()
	tr.handler.ServeHTTP(recorder, incoming)
	response := recorder.Result()
	response.Request = req
	tr.mu.Lock()
	tr.lastStatus = response.StatusCode
	tr.requests++
	if response.Header.Get("Mcp-Session-Id") != "" {
		tr.sessionIDs++
	}
	tr.mu.Unlock()
	return response, nil
}
func connectMCPClient(t *testing.T, handler http.Handler, token string) (*mcp.ClientSession, *mcpInProcessTransport, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	tr := &mcpInProcessTransport{handler: handler, token: token}
	client := mcp.NewClient(&mcp.Implementation{Name: "ai-buddy-test", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: "http://localhost/mcp", HTTPClient: &http.Client{Transport: tr}, DisableStandaloneSSE: true,
	}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		cancel()
		t.Fatalf("MCP SDK connect failed: %v", err)
	}
	t.Cleanup(func() { _ = session.Close(); cancel() })
	return session, tr, ctx
}
func callCurrentUser(ctx context.Context, session *mcp.ClientSession) (currentUser, error) {
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_current_user", Arguments: map[string]any{}})
	if err != nil {
		return currentUser{}, err
	}
	if result.IsError {
		return currentUser{}, fmt.Errorf("get_current_user returned a tool error")
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		return currentUser{}, err
	}
	var user currentUser
	if err := json.Unmarshal(data, &user); err != nil {
		return currentUser{}, err
	}
	// Текстовая копия должна представлять те же данные, что structuredContent.
	if len(result.Content) != 1 {
		return currentUser{}, errors.New("missing JSON text copy")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		return currentUser{}, errors.New("unexpected content type")
	}
	var textUser currentUser
	if err := json.Unmarshal([]byte(text.Text), &textUser); err != nil {
		return currentUser{}, err
	}
	if textUser.ID != user.ID || textUser.Role != user.Role {
		return currentUser{}, errors.New("text/structured content mismatch")
	}
	if (textUser.TeamID == nil) != (user.TeamID == nil) {
		return currentUser{}, errors.New("team nullability mismatch")
	}
	if user.TeamID != nil && *textUser.TeamID != *user.TeamID {
		return currentUser{}, errors.New("team mismatch")
	}
	return user, nil
}

func TestMCPConnectDiscoverAndGetCurrentUser(t *testing.T) {
	tokens, _, handler := newMCPFixture()
	token := issueMCPToken(t, tokens, "u-1")
	session, tr, ctx := connectMCPClient(t, handler, token)
	if session.InitializeResult().ProtocolVersion != "2026-07-28" {
		t.Fatal("wrong negotiated protocol version")
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 1 || tools.Tools[0].Name != "get_current_user" {
		t.Fatal("unexpected discovery result")
	}
	var schema struct {
		Type                 string         `json:"type"`
		AdditionalProperties bool           `json:"additionalProperties"`
		Properties           map[string]any `json:"properties"`
	}
	data, err := json.Marshal(tools.Tools[0].InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	if schema.Type != "object" || schema.AdditionalProperties || len(schema.Properties) != 0 {
		t.Fatal("tool must accept an empty object only")
	}
	user, err := callCurrentUser(ctx, session)
	if err != nil || user.ID != "u-1" || user.Role != "intern" || user.TeamID == nil || *user.TeamID != "team-a" {
		t.Fatalf("incorrect current user: %v", err)
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.requests < 3 || tr.sessionIDs != 0 {
		t.Fatal("expected authenticated stateless request/response exchange")
	}
}

func TestMCPNullableTeamAndCurrentRights(t *testing.T) {
	tokens, store, handler := newMCPFixture()
	token := issueMCPToken(t, tokens, "u-3")
	session, _, ctx := connectMCPClient(t, handler, token)
	user, err := callCurrentUser(ctx, session)
	if err != nil || user.TeamID != nil || user.ID != "u-3" {
		t.Fatal("null team does not satisfy output schema")
	}
	store.mu.Lock()
	updated := store.users["u-3"]
	updated.Role = "admin"
	store.users["u-3"] = updated
	store.mu.Unlock()
	user, err = callCurrentUser(ctx, session)
	if err != nil || user.Role != "admin" {
		t.Fatal("tool must read current user rights")
	}
}

func TestMCPRejectsIdentityArguments(t *testing.T) {
	tokens, store, handler := newMCPFixture()
	token := issueMCPToken(t, tokens, "u-1")
	session, _, ctx := connectMCPClient(t, handler, token)
	for _, args := range []map[string]any{{"user_id": "u-2"}, {"id": "u-2"}, {"role": "admin"}} {
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_current_user", Arguments: args})
		if err == nil && (result == nil || !result.IsError) {
			t.Fatal("unexpected identity arguments accepted")
		}
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.userReads != 0 {
		t.Fatal("invalid input reached user repository")
	}
}

func TestMCPRevokeAndExpiryAfterConnect(t *testing.T) {
	for _, kind := range []string{"revoke", "expiry"} {
		t.Run(kind, func(t *testing.T) {
			tokens, store, handler := newMCPFixture()
			token := issueMCPToken(t, tokens, "u-1")
			session, tr, ctx := connectMCPClient(t, handler, token)
			if _, err := callCurrentUser(ctx, session); err != nil {
				t.Fatal(err)
			}
			if kind == "revoke" {
				if err := tokens.Revoke(ctx, token); err != nil {
					t.Fatal(err)
				}
			} else {
				hash := sha256.Sum256([]byte(token))
				store.mu.Lock()
				record := store.records[hash]
				record.ExpiresAt = time.Now().Add(-time.Second)
				store.records[hash] = record
				store.mu.Unlock()
			}
			if _, err := callCurrentUser(ctx, session); err == nil {
				t.Fatal("SDK client reused revoked or expired identity")
			}
			tr.mu.Lock()
			status := tr.lastStatus
			tr.mu.Unlock()
			if status != http.StatusUnauthorized {
				t.Fatalf("got HTTP %d, want 401", status)
			}
		})
	}
}

func TestMCPHTTPAuthenticationOnEveryMethod(t *testing.T) {
	tokens, store, handler := newMCPFixture()
	unknown := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	revoked := issueMCPToken(t, tokens, "u-1")
	if err := tokens.Revoke(context.Background(), revoked); err != nil {
		t.Fatal(err)
	}
	expired := issueMCPToken(t, tokens, "u-1")
	hash := sha256.Sum256([]byte(expired))
	store.mu.Lock()
	record := store.records[hash]
	record.ExpiresAt = time.Now().Add(-time.Second)
	store.records[hash] = record
	store.mu.Unlock()
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		for _, token := range []string{"", "invalid", unknown, revoked, expired} {
			req := httptest.NewRequest(method, "http://localhost/mcp", strings.NewReader(`{}`))
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			req.Header.Set("Mcp-Session-Id", "previous-session-does-not-authorize")
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			if rr.Code != http.StatusUnauthorized || rr.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatalf("%s accepted invalid identity: HTTP %d", method, rr.Code)
			}
		}
	}
}

func TestMCPStorageFailureIs503(t *testing.T) {
	tokens, store, handler := newMCPFixture()
	token := issueMCPToken(t, tokens, "u-1")
	store.findErr = fmt.Errorf("synthetic Redis failure: %w", apperr.ErrUnavailable)
	req := httptest.NewRequest(http.MethodPost, "http://localhost/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503", rr.Code)
	}
	if strings.Contains(rr.Body.String(), "synthetic Redis failure") || strings.Contains(rr.Body.String(), token) {
		t.Fatal("internal details leaked")
	}
}

func TestMCPUserFailureIsSafeToolError(t *testing.T) {
	tokens, store, handler := newMCPFixture()
	token := issueMCPToken(t, tokens, "u-1")
	session, _, ctx := connectMCPClient(t, handler, token)
	store.userErr = errors.New("private SQL details must not reach tool result")
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_current_user", Arguments: map[string]any{}})
	if err != nil || result == nil || !result.IsError {
		t.Fatalf("expected controlled tool error: %v", err)
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "private SQL") || strings.Contains(string(data), token) {
		t.Fatal("private details leaked")
	}
}

func TestMCPParallelUsersStayIsolated(t *testing.T) {
	tokens, _, handler := newMCPFixture()
	first := issueMCPToken(t, tokens, "u-1")
	second := issueMCPToken(t, tokens, "u-2")
	one, _, ctx1 := connectMCPClient(t, handler, first)
	two, _, ctx2 := connectMCPClient(t, handler, second)
	var wg sync.WaitGroup
	for _, tc := range []struct {
		session  *mcp.ClientSession
		ctx      context.Context
		id, team string
	}{
		{one, ctx1, "u-1", "team-a"}, {two, ctx2, "u-2", "team-b"},
	} {
		wg.Add(1)
		go func(tc struct {
			session  *mcp.ClientSession
			ctx      context.Context
			id, team string
		}) {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				user, err := callCurrentUser(tc.ctx, tc.session)
				if err != nil || user.ID != tc.id || user.TeamID == nil || *user.TeamID != tc.team {
					t.Errorf("cross-user identity or tool failure: want %s/%s, err=%v", tc.id, tc.team, err)
					return
				}
			}
		}(tc)
	}
	wg.Wait()
	if err := tokens.Revoke(ctx1, first); err != nil {
		t.Fatal(err)
	}
	if _, err := callCurrentUser(ctx1, one); err == nil {
		t.Fatal("first session still works after revoke")
	}
	user, err := callCurrentUser(ctx2, two)
	if err != nil || user.ID != "u-2" {
		t.Fatal("revoking one run affected another user")
	}
}

// Эмулируем отзыв после HTTP-проверки, до выполнения инструмента.
type revokeBetweenChecks struct {
	tokens *auth.RunTokenService
	armed  atomic.Bool
}

func (r *revokeBetweenChecks) Authenticate(ctx context.Context, token string) (auth.RunToken, error) {
	record, err := r.tokens.Authenticate(ctx, token)
	if err == nil && r.armed.Load() {
		err = r.tokens.Revoke(ctx, token)
	}
	return record, err
}
func (r *revokeBetweenChecks) AuthorizeTool(ctx context.Context, token, tool string) (auth.RunToken, error) {
	return r.tokens.AuthorizeTool(ctx, token, tool)
}
func TestMCPToolRechecksRevokedToken(t *testing.T) {
	tokens, store, _ := newMCPFixture()
	token := issueMCPToken(t, tokens, "u-1")
	boundary := &revokeBetweenChecks{tokens: tokens}
	handler := NewHandler(boundary, store)
	session, _, ctx := connectMCPClient(t, handler, token)
	boundary.armed.Store(true)
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_current_user", Arguments: map[string]any{}})
	if err != nil || result == nil || !result.IsError {
		t.Fatalf("tool did not recheck revoked token: %v", err)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.userReads != 0 {
		t.Fatal("revoked tool reached user repository")
	}
}
