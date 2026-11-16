package chat

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/actions"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/google/uuid"
)

type chatActionsRepository struct {
	actions.Repository
	action                actions.Action
	confirmed             bool
	lookupErr, confirmErr error
}

func (r *chatActionsRepository) FindOwned(_ context.Context, id, owner string) (actions.Action, error) {
	return r.Find(context.Background(), id, owner, r.action.ConversationID)
}
func (r *chatActionsRepository) Find(_ context.Context, id, owner, conversation string) (actions.Action, error) {
	if r.lookupErr != nil {
		return actions.Action{}, r.lookupErr
	}
	if id != r.action.ID || owner != r.action.OwnerID || conversation != r.action.ConversationID {
		return actions.Action{}, apperr.ErrNotFound
	}
	return r.action, nil
}
func (r *chatActionsRepository) Confirm(_ context.Context, id, owner, conversation, request string, now time.Time) (actions.Action, bool, error) {
	if r.confirmErr != nil {
		return actions.Action{}, false, r.confirmErr
	}
	a, err := r.Find(context.Background(), id, owner, conversation)
	if err != nil {
		return a, false, err
	}
	fresh := !r.confirmed
	r.confirmed = true
	if fresh {
		r.action.ConfirmedAt = &now
		r.action.ConfirmedRequestID = &request
	}
	return r.action, fresh, nil
}
func chatActionFixture() *chatActionsRepository {
	return &chatActionsRepository{action: actions.Action{ID: uuid.NewString(), OwnerID: "u-1", ConversationID: testConversationID, Kind: actions.CreateLeaveKind, Args: json.RawMessage(`{"date":"2099-12-01","private":"never expose"}`), PublicArgs: json.RawMessage(`{"date":"2099-12-01"}`), Status: actions.NeedsConfirmation, ExpiresAt: time.Now().Add(time.Minute)}}
}

func TestConfirmActionUsesScopedRunAndNeverStartsSecondRun(t *testing.T) {
	for _, status := range []actions.Status{actions.Done, actions.Unknown, actions.Running} {
		t.Run(string(status), func(t *testing.T) {
			repo := chatActionFixture()
			// Аргументы исполнения должны соответствовать поддерживаемому сценарию.
			repo.action.Args = json.RawMessage(`{"date":"2099-12-01"}`)
			calls, saves, revokes := 0, 0, 0
			tokens := &testTokens{issue: func(_ context.Context, scope auth.RunScope) (string, error) {
				if scope.UserID != "u-1" || scope.ConversationID != testConversationID || scope.ConfirmedActionID != repo.action.ID || repo.action.ConfirmedRequestID == nil || scope.RequestID != *repo.action.ConfirmedRequestID || !slices.Contains(scope.AllowedTools, "execute_action") || slices.Contains(scope.AllowedTools, "prepare_action") {
					t.Fatal("confirmation widened run scope")
				}
				return "test-token", nil
			}, revoke: func(context.Context, string) error { revokes++; return nil }}
			agent := testAgent(func(_ context.Context, input agentclient.Request) (agentclient.Response, error) {
				calls++
				if input.Message != "" || input.ConfirmedActionID == nil || *input.ConfirmedActionID != repo.action.ID {
					t.Fatal("invalid confirmed agent request")
				}
				repo.action.Status = status
				repo.action.Result = json.RawMessage(`{"status":"submitted"}`)
				return agentclient.Response{RequestID: input.RequestID, Reply: "Заявка отправлена", Sources: []agentclient.Source{}}, nil
			})
			conversations := &testConversations{saveReply: func(_ context.Context, _, _, text string, _ AssistantReply) error {
				saves++
				if !strings.Contains(text, repo.action.ID) {
					t.Fatal("confirmation missing from saved exchange")
				}
				return nil
			}}
			service, err := NewService(conversations, agent, tokens, time.Second, time.Second, actions.NewService(repo, nil, time.Second))
			if err != nil {
				t.Fatal(err)
			}
			first, err := service.ConfirmAction(context.Background(), auth.User{ID: "u-1", Role: "intern"}, repo.action.ID)
			if err != nil || len(first.Actions) != 1 || first.Actions[0].Status != string(status) {
				t.Fatal("canonical result missing", err)
			}
			if status != actions.Done && strings.HasPrefix(first.Reply, "Заявка отправлена") {
				t.Fatal("unconfirmed outcome presented as success")
			}
			repeat, err := service.ConfirmAction(context.Background(), auth.User{ID: "u-1", Role: "intern"}, repo.action.ID)
			if err != nil || len(repeat.Actions) != 1 || calls != 1 || saves != 1 || revokes != 1 {
				t.Fatalf("repeat started work: calls=%d saves=%d revokes=%d err=%v", calls, saves, revokes, err)
			}
		})
	}
}

func TestChatReplacesModelCardWithCanonicalPublicData(t *testing.T) {
	repo := chatActionFixture()
	service, err := NewService(&testConversations{}, testAgent(func(_ context.Context, input agentclient.Request) (agentclient.Response, error) {
		return agentclient.Response{RequestID: input.RequestID, Reply: "draft", Actions: []agentclient.Action{{ID: repo.action.ID, Kind: "invented", Args: map[string]any{"private": "invented"}, Status: "done"}}, Sources: []agentclient.Source{}}, nil
	}), &testTokens{}, time.Second, time.Second, actions.NewService(repo, nil, time.Second))
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.Send(context.Background(), auth.User{ID: "u-1", Role: "intern"}, testConversationID, "Отгул")
	if err != nil || len(result.Actions) != 1 || result.Actions[0].Kind != actions.CreateLeaveKind || result.Actions[0].Status != "needs_confirmation" || result.Actions[0].Args["date"] != "2099-12-01" {
		t.Fatal("untrusted card was not replaced", err)
	}
	if _, ok := result.Actions[0].Args["private"]; ok {
		t.Fatal("private argument exposed")
	}
	repo.lookupErr = apperr.ErrNotFound
	if _, err := service.Send(context.Background(), auth.User{ID: "u-1", Role: "intern"}, testConversationID, "Отгул"); !errors.Is(err, apperr.ErrUnavailable) {
		t.Fatal("foreign action card accepted", err)
	}
}

func TestConfirmActionRejectsMissingServiceForeignActionAndFailedConfirmation(t *testing.T) {
	service := newTestService(t, &testConversations{}, testAgent(successfulAgent), &testTokens{})
	user := auth.User{ID: "u-1", Role: "intern"}
	if _, err := service.ConfirmAction(context.Background(), user, uuid.NewString()); !errors.Is(err, apperr.ErrUnavailable) {
		t.Fatal(err)
	}
	repo := chatActionFixture()
	repo.action.Args = json.RawMessage(`{"date":"2099-12-01"}`)
	service.actions = actions.NewService(repo, nil, time.Second)
	if _, err := service.ConfirmAction(context.Background(), user, uuid.NewString()); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatal(err)
	}
	repo.confirmErr = actions.ErrExpired
	if _, err := service.ConfirmAction(context.Background(), user, repo.action.ID); !errors.Is(err, actions.ErrExpired) {
		t.Fatal(err)
	}
}
