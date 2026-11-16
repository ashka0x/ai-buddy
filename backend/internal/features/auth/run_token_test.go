package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
)

type runTokenTestRepository struct {
	mu                          sync.Mutex
	tokens                      map[[32]byte]RunToken
	saveErr, findErr, deleteErr error
	saves                       int
}

func (r *runTokenTestRepository) SaveRunToken(_ context.Context, token RunToken) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.saveErr != nil {
		return r.saveErr
	}
	r.tokens[token.TokenHash] = token
	r.saves++
	return nil
}
func (r *runTokenTestRepository) FindRunToken(_ context.Context, hash [32]byte) (RunToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.findErr != nil {
		return RunToken{}, r.findErr
	}
	token, ok := r.tokens[hash]
	if !ok {
		return RunToken{}, apperr.ErrNotFound
	}
	return token, nil
}
func (r *runTokenTestRepository) DeleteRunToken(_ context.Context, hash [32]byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.deleteErr != nil {
		return r.deleteErr
	}
	delete(r.tokens, hash)
	return nil
}
func runScopeFixture() RunScope {
	return RunScope{UserID: "u-1", ConversationID: "conversation-1", RequestID: "11111111-1111-4111-8111-111111111111", AllowedTools: []string{"get_current_user"}}
}
func newRunTokenTestService() (*RunTokenService, *runTokenTestRepository) {
	repo := &runTokenTestRepository{tokens: make(map[[32]byte]RunToken)}
	service := NewRunTokenService(repo)
	service.now = func() time.Time { return time.Date(2030, 1, 2, 3, 4, 5, 123456789, time.UTC) }
	return service, repo
}
func issueRunToken(t *testing.T, s *RunTokenService, scope RunScope) string {
	t.Helper()
	token, err := s.Issue(context.Background(), scope)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestRunTokenIssueScopeAndTTL(t *testing.T) {
	s, r := newRunTokenTestService()
	scope := runScopeFixture()
	token := issueRunToken(t, s, scope)
	bytes, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(bytes) != 32 {
		t.Fatal("issued token must encode 32 random bytes")
	}
	hash := sha256.Sum256([]byte(token))
	record, ok := r.tokens[hash]
	if !ok || record.TokenHash != hash {
		t.Fatal("repository must receive token hash")
	}
	// Проверяем именно 180 секунд, независимо от значения константы в реализации.
	want := s.now().Add(180 * time.Second).UTC().Truncate(time.Millisecond)
	if record.ExpiresAt != want {
		t.Fatalf("wrong expiry: got %v, want %v", record.ExpiresAt, want)
	}
	if record.Scope.UserID != scope.UserID || record.Scope.ConversationID != scope.ConversationID || record.Scope.RequestID != scope.RequestID || !slices.Equal(record.Scope.AllowedTools, scope.AllowedTools) {
		t.Fatal("scope was not preserved")
	}
	scope.AllowedTools[0] = "execute_action"
	if r.tokens[hash].Scope.AllowedTools[0] != "get_current_user" {
		t.Fatal("caller can mutate stored tool scope")
	}
	another := issueRunToken(t, s, runScopeFixture())
	if another == token {
		t.Fatal("run tokens must be fresh")
	}
}

func TestRunTokenRejectsInvalidScope(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*RunScope)
	}{
		{"missing_user", func(s *RunScope) { s.UserID = " \t" }},
		{"missing_conversation", func(s *RunScope) { s.ConversationID = "" }},
		{"invalid_request_id", func(s *RunScope) { s.RequestID = "invalid" }},
		{"missing_request_id", func(s *RunScope) { s.RequestID = "" }},
		{"no_tools", func(s *RunScope) { s.AllowedTools = nil }},
		{"blank_tool", func(s *RunScope) { s.AllowedTools = []string{""} }},
		{"unknown_tool", func(s *RunScope) { s.AllowedTools = []string{"unknown"} }},
		{"execute_not_implemented", func(s *RunScope) { s.AllowedTools = []string{"execute_action"} }},
		{"duplicate_tools", func(s *RunScope) { s.AllowedTools = []string{"get_current_user", "get_current_user"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, r := newRunTokenTestService()
			scope := runScopeFixture()
			tc.change(&scope)
			token, err := s.Issue(context.Background(), scope)
			if token != "" || !errors.Is(err, apperr.ErrInvalidArgument) || r.saves != 0 {
				t.Fatal("invalid scope was issued")
			}
		})
	}
}

func TestRunTokenIssueFailures(t *testing.T) {
	s, r := newRunTokenTestService()
	r.saveErr = fmt.Errorf("redis failure: %w", apperr.ErrUnavailable)
	token, err := s.Issue(context.Background(), runScopeFixture())
	if token != "" || !errors.Is(err, apperr.ErrUnavailable) {
		t.Fatal("failed persistence must not expose token")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	token, err = s.Issue(ctx, runScopeFixture())
	if token != "" || !errors.Is(err, context.Canceled) {
		t.Fatal("canceled run was issued")
	}
}

func TestRunTokenAuthorizationDoesNotRefreshOrWidenScope(t *testing.T) {
	s, r := newRunTokenTestService()
	token := issueRunToken(t, s, runScopeFixture())
	hash := sha256.Sum256([]byte(token))
	expiry := r.tokens[hash].ExpiresAt
	record, err := s.AuthorizeTool(context.Background(), token, "get_current_user")
	if err != nil || record.Scope.UserID != "u-1" {
		t.Fatal(err)
	}
	record.Scope.AllowedTools[0] = "execute_action"
	if _, err := s.AuthorizeTool(context.Background(), token, "execute_action"); !errors.Is(err, apperr.ErrForbidden) {
		t.Fatal("forbidden tool accepted")
	}
	if _, err := s.AuthorizeTool(context.Background(), token, "unknown"); !errors.Is(err, apperr.ErrForbidden) {
		t.Fatal("unknown tool accepted")
	}
	if r.saves != 1 || r.tokens[hash].ExpiresAt != expiry {
		t.Fatal("validation must not refresh TTL or rewrite token")
	}
	s.now = func() time.Time { return expiry }
	if _, err := s.Authenticate(context.Background(), token); !errors.Is(err, apperr.ErrUnauthorized) {
		t.Fatal("expiry boundary accepted")
	}
}

func TestRunTokenRevoke(t *testing.T) {
	s, _ := newRunTokenTestService()
	token := issueRunToken(t, s, runScopeFixture())
	for i := 0; i < 2; i++ {
		if err := s.Revoke(context.Background(), token); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AuthorizeTool(context.Background(), token, "get_current_user"); !errors.Is(err, apperr.ErrUnauthorized) {
		t.Fatal("revoked token accepted")
	}
}

func TestRunTokenRejectsMalformedAndUnknownTokens(t *testing.T) {
	s, r := newRunTokenTestService()
	r.findErr = errors.New("must not reach storage")
	r.deleteErr = r.findErr
	for _, token := range []string{"", "short", strings.Repeat("!", 43), strings.Repeat("A", 42) + "B"} {
		if _, err := s.Authenticate(context.Background(), token); !errors.Is(err, apperr.ErrUnauthorized) {
			t.Fatal(err)
		}
		if err := s.Revoke(context.Background(), token); !errors.Is(err, apperr.ErrUnauthorized) {
			t.Fatal(err)
		}
	}
	r.findErr = nil
	unknown := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	if _, err := s.Authenticate(context.Background(), unknown); !errors.Is(err, apperr.ErrUnauthorized) {
		t.Fatal("unknown token accepted")
	}
}

func TestRunTokenStorageFailures(t *testing.T) {
	s, r := newRunTokenTestService()
	token := issueRunToken(t, s, runScopeFixture())
	r.findErr = fmt.Errorf("redis failure: %w", apperr.ErrUnavailable)
	if _, err := s.Authenticate(context.Background(), token); !errors.Is(err, apperr.ErrUnavailable) {
		t.Fatal("Redis failure became unauthorized")
	}
	r.deleteErr = r.findErr
	if err := s.Revoke(context.Background(), token); !errors.Is(err, apperr.ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestRunTokenCorruptStoredScope(t *testing.T) {
	for _, kind := range []string{"scope", "hash"} {
		t.Run(kind, func(t *testing.T) {
			s, r := newRunTokenTestService()
			token := issueRunToken(t, s, runScopeFixture())
			hash := sha256.Sum256([]byte(token))
			record := r.tokens[hash]
			if kind == "scope" {
				record.Scope.UserID = ""
			} else {
				record.TokenHash = [32]byte{}
			}
			r.tokens[hash] = record
			got, err := s.Authenticate(context.Background(), token)
			if err == nil || got.Scope.UserID != "" {
				t.Fatal("corrupt stored record accepted")
			}
		})
	}
}

func TestRunTokenParallelUsersAndRevoke(t *testing.T) {
	s, _ := newRunTokenTestService()
	firstScope := runScopeFixture()
	secondScope := runScopeFixture()
	secondScope.UserID = "u-2"
	secondScope.ConversationID = "conversation-2"
	secondScope.RequestID = "22222222-2222-4222-8222-222222222222"
	first := issueRunToken(t, s, firstScope)
	second := issueRunToken(t, s, secondScope)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			record, err := s.AuthorizeTool(context.Background(), first, "get_current_user")
			if err != nil && !errors.Is(err, apperr.ErrUnauthorized) {
				t.Error(err)
				return
			}
			if err == nil && (record.Scope.UserID != "u-1" || record.Scope.ConversationID != "conversation-1") {
				t.Error("first user's scope mixed")
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			record, err := s.AuthorizeTool(context.Background(), second, "get_current_user")
			if err != nil || record.Scope.UserID != "u-2" || record.Scope.ConversationID != "conversation-2" {
				t.Error("second user's scope mixed")
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		if err := s.Revoke(context.Background(), first); err != nil {
			t.Error(err)
		}
	}()
	wg.Wait()
	if _, err := s.Authenticate(context.Background(), first); !errors.Is(err, apperr.ErrUnauthorized) {
		t.Fatal("revoked token accepted")
	}
	if _, err := s.Authenticate(context.Background(), second); err != nil {
		t.Fatal("another user's token was revoked")
	}
}
