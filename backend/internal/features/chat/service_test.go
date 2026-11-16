package chat

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/google/uuid"
)

const testConversationID = "123e4567-e89b-42d3-a456-426614174000"

type testConversations struct {
	list      func(context.Context, string) ([]Conversation, error)
	create    func(context.Context, string, string) (Conversation, error)
	find      func(context.Context, string, string) (Conversation, error)
	recent    func(context.Context, string, string) ([]Message, error)
	save      func(context.Context, string, string, string, string) error
	saveReply func(context.Context, string, string, string, AssistantReply) error
}

func (r *testConversations) ListConversations(ctx context.Context, owner string) ([]Conversation, error) {
	if r.list != nil {
		return r.list(ctx, owner)
	}
	return []Conversation{}, nil
}

func (r *testConversations) CreateConversation(ctx context.Context, id, owner string) (Conversation, error) {
	if r.create != nil {
		return r.create(ctx, id, owner)
	}
	return Conversation{ID: id, OwnerID: owner}, nil
}
func (r *testConversations) FindConversation(ctx context.Context, id, owner string) (Conversation, error) {
	if r.find != nil {
		return r.find(ctx, id, owner)
	}
	return Conversation{ID: id, OwnerID: owner}, nil
}
func (r *testConversations) RecentMessages(ctx context.Context, id, owner string) ([]Message, error) {
	if r.recent != nil {
		return r.recent(ctx, id, owner)
	}
	return []Message{}, nil
}
func (r *testConversations) SaveExchange(ctx context.Context, id, owner, question string, reply AssistantReply) error {
	if r.saveReply != nil {
		return r.saveReply(ctx, id, owner, question, reply)
	}
	if r.save != nil {
		return r.save(ctx, id, owner, question, reply.Content)
	}
	return nil
}

type testAgent func(context.Context, agentclient.Request) (agentclient.Response, error)

func (a testAgent) Chat(ctx context.Context, req agentclient.Request) (agentclient.Response, error) {
	return a(ctx, req)
}

func (a testAgent) Stream(context.Context, agentclient.Request, func(agentclient.StatusEvent) error) (agentclient.Response, error) {
	return agentclient.Response{}, errors.New("unexpected streaming call in a JSON test")
}

type testTokens struct {
	issue  func(context.Context, auth.RunScope) (string, error)
	revoke func(context.Context, string) error
}

func (r *testTokens) Issue(ctx context.Context, scope auth.RunScope) (string, error) {
	if r.issue != nil {
		return r.issue(ctx, scope)
	}
	return "test-run-secret", nil
}
func (r *testTokens) Revoke(ctx context.Context, token string) error {
	if r.revoke != nil {
		return r.revoke(ctx, token)
	}
	return nil
}

func successfulAgent(_ context.Context, req agentclient.Request) (agentclient.Response, error) {
	return agentclient.Response{
		Version: "1", RequestID: req.RequestID, Reply: "answer",
		Actions: []agentclient.Action{}, Sources: []agentclient.Source{},
	}, nil
}

func newTestService(t *testing.T, repo *testConversations, agent testAgent, tokens *testTokens) *Service {
	t.Helper()
	s, err := NewService(repo, agent, tokens, time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func assertFinalizationContext(t *testing.T, ctx context.Context) {
	t.Helper()
	if err := ctx.Err(); err != nil {
		t.Errorf("finalization inherits cancellation: %v", err)
	}
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > time.Second {
		t.Error("finalization must have its own bounded deadline")
	}
}

func TestNewServiceRejectsInvalidTimeouts(t *testing.T) {
	for _, durations := range [][2]time.Duration{
		{0, time.Second}, {-time.Second, time.Second},
		{time.Second, 0}, {time.Second, -time.Second},
	} {
		s, err := NewService(nil, nil, nil, durations[0], durations[1])
		if s != nil || !errors.Is(err, apperr.ErrInvalidArgument) {
			t.Fatal("invalid timeouts must be rejected")
		}
	}
}

func TestCreateConversationUsesFreshIDAndVerifiedOwner(t *testing.T) {
	var ids []string
	repo := &testConversations{create: func(_ context.Context, id, owner string) (Conversation, error) {
		if err := uuid.Validate(id); err != nil || owner != "u-1" {
			t.Error("invalid generated ID or owner")
		}
		ids = append(ids, id)
		return Conversation{ID: id, OwnerID: owner}, nil
	}}
	s := newTestService(t, repo, successfulAgent, &testTokens{})
	if _, err := s.CreateConversation(context.Background(), auth.User{}); !errors.Is(err, apperr.ErrUnauthorized) {
		t.Fatal("missing user was accepted")
	}
	for range 2 {
		if _, err := s.CreateConversation(context.Background(), auth.User{ID: "u-1"}); err != nil {
			t.Fatal(err)
		}
	}
	if len(ids) != 2 || ids[0] == ids[1] {
		t.Fatal("conversation IDs must be fresh")
	}
}

func TestSendRejectsInvalidInputBeforeDependencies(t *testing.T) {
	// nil dependencies deliberately prove validation happens before any I/O.
	s, err := NewService(nil, nil, nil, time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, user, id, text string
		want                 error
	}{
		{"no user", "", testConversationID, "hello", apperr.ErrUnauthorized},
		{"bad UUID", "u-1", "invalid", "hello", apperr.ErrInvalidArgument},
		{"blank", "u-1", testConversationID, " \n\t", apperr.ErrInvalidArgument},
		{"too long", "u-1", testConversationID, strings.Repeat("я", MaxMessageRunes+1), apperr.ErrInvalidArgument},
		{"invalid UTF8", "u-1", testConversationID, string([]byte{0xff}), apperr.ErrInvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.Send(context.Background(), auth.User{ID: tc.user}, tc.id, tc.text); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestSendPassesTrustedScopeAndSavesPairInOrder(t *testing.T) {
	var events []string
	var scope auth.RunScope
	team := "team-a"
	user := auth.User{ID: "u-1", Role: "intern", TeamID: &team}
	text := "  " + strings.Repeat("я", MaxMessageRunes-4) + "  "
	repo := &testConversations{
		find: func(_ context.Context, id, owner string) (Conversation, error) {
			events = append(events, "find")
			if id != testConversationID || owner != user.ID {
				t.Error("wrong owner or non-canonical ID")
			}
			return Conversation{ID: id, OwnerID: owner}, nil
		},
		recent: func(context.Context, string, string) ([]Message, error) {
			events = append(events, "history")
			return []Message{{Role: "user", Content: "old question"}, {Role: "assistant", Content: "old answer"}}, nil
		},
		save: func(ctx context.Context, id, owner, question, reply string) error {
			events = append(events, "save")
			assertFinalizationContext(t, ctx)
			if id != testConversationID || owner != user.ID || question != text || reply != "answer" {
				t.Error("incorrect saved exchange")
			}
			return nil
		},
	}
	tokens := &testTokens{
		issue: func(_ context.Context, input auth.RunScope) (string, error) {
			events = append(events, "issue")
			scope = input
			return "test-run-secret", nil
		},
		revoke: func(ctx context.Context, token string) error {
			events = append(events, "revoke")
			assertFinalizationContext(t, ctx)
			if token != "test-run-secret" {
				t.Error("wrong revoked token")
			}
			return nil
		},
	}
	agent := testAgent(func(ctx context.Context, req agentclient.Request) (agentclient.Response, error) {
		events = append(events, "agent")
		if scope.UserID != user.ID || scope.ConversationID != testConversationID ||
			!reflect.DeepEqual(scope.AllowedTools, []string{"get_current_user"}) || uuid.Validate(scope.RequestID) != nil {
			t.Error("invalid trusted run scope")
		}
		if req.Version != "1" || req.RequestID != scope.RequestID || req.ConversationID != scope.ConversationID ||
			!reflect.DeepEqual(req.User, agentclient.UserContext{ID: user.ID, Role: user.Role, TeamID: user.TeamID, Attributes: map[string]string{}}) ||
			req.Message != text || req.ConfirmedActionID != nil || req.ExecutionContext.RunToken != "test-run-secret" {
			t.Error("incorrect agent request")
		}
		if !reflect.DeepEqual(req.History, []agentclient.Message{{Role: "user", Content: "old question"}, {Role: "assistant", Content: "old answer"}}) {
			t.Error("history must preserve order and exclude the current message")
		}
		return successfulAgent(ctx, req)
	})
	s := newTestService(t, repo, agent, tokens)
	response, err := s.Send(context.Background(), user, strings.ToUpper(testConversationID), text)
	if err != nil || response.RequestID != scope.RequestID {
		t.Fatalf("send failed: %v", err)
	}
	if !reflect.DeepEqual(events, []string{"find", "history", "issue", "agent", "save", "revoke"}) {
		t.Fatalf("incorrect processing order: %v", events)
	}
}

func TestSendFailurePathsCleanUpAndReleaseConversation(t *testing.T) {
	failure := errors.New("dependency failure")
	for _, stage := range []string{"find", "history", "issue", "agent", "actions", "save"} {
		t.Run(stage, func(t *testing.T) {
			var issued, called, saved, revoked int
			repo := &testConversations{
				find: func(_ context.Context, id, owner string) (Conversation, error) {
					if stage == "find" {
						return Conversation{}, apperr.ErrNotFound
					}
					return Conversation{ID: id, OwnerID: owner}, nil
				},
				recent: func(context.Context, string, string) ([]Message, error) {
					if stage == "history" {
						return nil, failure
					}
					return nil, nil
				},
				save: func(context.Context, string, string, string, string) error {
					saved++
					return failure
				},
			}
			tokens := &testTokens{
				issue: func(context.Context, auth.RunScope) (string, error) {
					issued++
					if stage == "issue" {
						return "", failure
					}
					return "test-run-secret", nil
				},
				revoke: func(context.Context, string) error { revoked++; return nil },
			}
			agent := testAgent(func(ctx context.Context, req agentclient.Request) (agentclient.Response, error) {
				called++
				if stage == "agent" {
					return agentclient.Response{}, failure
				}
				response, err := successfulAgent(ctx, req)
				if stage == "actions" {
					response.Actions = []agentclient.Action{{ID: "untrusted-action"}}
				}
				return response, err
			})
			s := newTestService(t, repo, agent, tokens)
			_, err := s.Send(context.Background(), auth.User{ID: "u-1"}, testConversationID, "hello")
			if err == nil {
				t.Fatal("failure returned success")
			}
			if (stage == "agent" || stage == "actions") && !errors.Is(err, apperr.ErrUnavailable) {
				t.Error("agent failure must map to unavailable")
			}
			if stage == "find" && !errors.Is(err, apperr.ErrNotFound) {
				t.Error("ownership failure must stay not found")
			}
			if stage != "find" && stage != "actions" && !errors.Is(err, failure) {
				t.Error("underlying error was lost")
			}
			wantCalls := map[string][4]int{
				"find": {}, "history": {}, "issue": {1, 0, 0, 0},
				"agent": {1, 1, 0, 1}, "actions": {1, 1, 0, 1}, "save": {1, 1, 1, 1},
			}
			if got := [4]int{issued, called, saved, revoked}; got != wantCalls[stage] {
				t.Errorf("dependency calls = %v, want %v", got, wantCalls[stage])
			}
			if !s.tryStart(testConversationID) {
				t.Fatal("failed turn left the conversation busy")
			}
			s.finish(testConversationID)
		})
	}
}

func TestSendKeepsControlledAgentError(t *testing.T) {
	controlled := &agentclient.AgentError{Code: "llm_timeout", Message: "Try later", Retryable: true}
	saved := false
	repo := &testConversations{save: func(_ context.Context, _, _, question, reply string) error {
		saved = question == "hello" && reply == "Try later"
		return nil
	}}
	agent := testAgent(func(ctx context.Context, req agentclient.Request) (agentclient.Response, error) {
		if req.History == nil {
			t.Error("empty history must be [] rather than nil")
		}
		response, err := successfulAgent(ctx, req)
		response.Reply, response.Error = "Try later", controlled
		return response, err
	})
	s := newTestService(t, repo, agent, &testTokens{})
	response, err := s.Send(context.Background(), auth.User{ID: "u-1"}, testConversationID, "hello")
	if err != nil || response.Error != controlled || !saved {
		t.Fatal("controlled error must stay in the saved successful transport response")
	}
}

func TestSendCancellationStillRevokesAndPreservesReceivedReply(t *testing.T) {
	for _, received := range []bool{false, true} {
		name := "cancel before reply"
		if received {
			name = "cancel after reply"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			saved, revoked := false, false
			repo := &testConversations{save: func(ctx context.Context, _, _, _, _ string) error {
				assertFinalizationContext(t, ctx)
				saved = true
				return nil
			}}
			tokens := &testTokens{revoke: func(ctx context.Context, _ string) error {
				assertFinalizationContext(t, ctx)
				revoked = true
				return nil
			}}
			agent := testAgent(func(ctx context.Context, req agentclient.Request) (agentclient.Response, error) {
				cancel()
				if !received {
					return agentclient.Response{}, ctx.Err()
				}
				return successfulAgent(ctx, req)
			})
			s := newTestService(t, repo, agent, tokens)
			_, err := s.Send(ctx, auth.User{ID: "u-1"}, testConversationID, "hello")
			if !received && !errors.Is(err, context.Canceled) || received && err != nil {
				t.Fatalf("incorrect cancellation result: %v", err)
			}
			if !revoked || saved != received {
				t.Fatal("incorrect save/revoke behavior after cancellation")
			}
		})
	}
}

func TestSendRevokeFailureDoesNotDiscardSavedResponseOrLogToken(t *testing.T) {
	var logs bytes.Buffer
	ctx := ctxlog.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logs, nil)))
	tokens := &testTokens{revoke: func(context.Context, string) error { return errors.New("redis down") }}
	s := newTestService(t, &testConversations{}, successfulAgent, tokens)
	response, err := s.Send(ctx, auth.User{ID: "u-1"}, testConversationID, "hello")
	if err != nil || response.Reply != "answer" {
		t.Fatal("cleanup failure discarded a saved response")
	}
	if logs.Len() == 0 || strings.Contains(logs.String(), "test-run-secret") {
		t.Fatal("cleanup must be logged without the token")
	}
}

func TestSendSerializesSameConversationAndAllowsDifferentOnes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	entered := make(chan string, 2)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	agent := testAgent(func(ctx context.Context, req agentclient.Request) (agentclient.Response, error) {
		entered <- req.ConversationID
		select {
		case <-release:
			return successfulAgent(ctx, req)
		case <-ctx.Done():
			return agentclient.Response{}, ctx.Err()
		}
	})
	repo := &testConversations{find: func(_ context.Context, id, owner string) (Conversation, error) {
		if owner != "u-1" {
			return Conversation{}, apperr.ErrNotFound
		}
		return Conversation{ID: id, OwnerID: owner}, nil
	}}
	var revokes atomic.Int32
	tokens := &testTokens{revoke: func(context.Context, string) error { revokes.Add(1); return nil }}
	s := newTestService(t, repo, agent, tokens)
	s.requestTimeout = 4 * time.Second
	results := make(chan error, 2)
	start := func(id string) {
		go func() {
			_, err := s.Send(ctx, auth.User{ID: "u-1"}, id, "hello")
			results <- err
		}()
	}
	waitEntered := func() {
		t.Helper()
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("different conversations did not run concurrently")
		}
	}
	start(testConversationID)
	waitEntered()
	if _, err := s.Send(ctx, auth.User{ID: "u-1"}, strings.ToUpper(testConversationID), "second"); !errors.Is(err, ErrConversationBusy) || !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("same conversation must return busy immediately: %v", err)
	}
	if _, err := s.Send(ctx, auth.User{ID: "u-2"}, testConversationID, "foreign"); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatal("foreign user must not learn whether the conversation is busy")
	}
	start(uuid.NewString())
	waitEntered()
	unblock()
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if revokes.Load() != 2 {
		t.Fatal("each active turn must revoke its token")
	}
	// Повторное обращение после завершения должно снова быть разрешено.
	if _, err := s.Send(ctx, auth.User{ID: "u-1"}, testConversationID, "next"); err != nil {
		t.Fatalf("conversation remained busy: %v", err)
	}
}
