package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/actions"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type toolActionsRepository struct {
	actions.Repository
	stored actions.Action
}

func (r *toolActionsRepository) Create(_ context.Context, a actions.Action) error {
	r.stored = a
	return nil
}
func (r *toolActionsRepository) Find(_ context.Context, id, owner, conversation string) (actions.Action, error) {
	if r.stored.ID != id || r.stored.OwnerID != owner || r.stored.ConversationID != conversation {
		return actions.Action{}, apperr.ErrNotFound
	}
	return r.stored, nil
}

func TestActionToolsValidateArgumentsScopeAndPublicEnvelope(t *testing.T) {
	tokens, store, _ := newMCPFixture()
	repo := &toolActionsRepository{}
	service := actions.NewService(repo, nil, time.Second)
	handler := NewHandler(tokens, store, service)
	conversation := uuid.NewString()
	token, err := tokens.Issue(context.Background(), auth.RunScope{UserID: "u-1", ConversationID: conversation, RequestID: uuid.NewString(), AllowedTools: []string{"prepare_action", "get_action"}})
	if err != nil {
		t.Fatal(err)
	}
	session, _, ctx := connectMCPClient(t, handler, token)
	call := func(name string, args map[string]any, wantCode string) actionEnvelope {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var body actionEnvelope
		if json.Unmarshal(data, &body) != nil {
			t.Fatalf("invalid action envelope: %s", data)
		}
		if strings.Contains(string(data), "owner_id") || strings.Contains(string(data), "conversation_id") {
			t.Fatal("private action fields leaked")
		}
		if wantCode == "" {
			if result.IsError || !body.OK || body.Error != nil || body.Action == nil {
				t.Fatalf("invalid success: %s", data)
			}
		} else if !result.IsError || body.OK || body.Error == nil || body.Error.Code != wantCode {
			t.Fatalf("invalid failure, want %s: %s", wantCode, data)
		}
		return body
	}
	for _, args := range []map[string]any{
		{}, {"kind": 123, "args": map[string]any{}}, {"kind": "other", "args": map[string]any{}},
		{"kind": "create_leave", "args": map[string]any{}},
		{"kind": "create_leave", "args": map[string]any{"date": "invalid"}},
		{"kind": "create_leave", "args": map[string]any{"date": "2099-12-01", "user_id": "other"}},
		{"kind": "create_leave", "args": map[string]any{"date": "2099-12-01"}, "user_id": "other"},
	} {
		call("prepare_action", args, "invalid_arguments")
	}
	if repo.stored.ID != "" {
		t.Fatal("invalid args created a draft")
	}
	body := call("prepare_action", map[string]any{"kind": "create_leave", "args": map[string]any{"date": "2099-12-01"}}, "")
	if body.Action.Tool != "execute_action" || body.Action.Status != actions.NeedsConfirmation || repo.stored.OwnerID != "u-1" {
		t.Fatal("incorrect saved identity or status")
	}
	call("get_action", map[string]any{"action_id": body.Action.ID}, "")
	call("get_action", map[string]any{"action_id": uuid.NewString()}, "action_not_found")
	call("get_action", map[string]any{"action_id": 123}, "invalid_arguments")
	call("get_action", map[string]any{"wrong": "value"}, "invalid_arguments")
	call("execute_action", map[string]any{"action_id": body.Action.ID}, "permission_denied")
	store.mu.Lock()
	store.userErr = errors.New("synthetic lookup error")
	store.mu.Unlock()
	call("get_action", map[string]any{"action_id": body.Action.ID}, "permission_denied")
}

func TestActionToolErrorCodes(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{actions.ErrExpired, "action_expired"}, {actions.ErrConfirmationRequired, "confirmation_required"}, {actions.ErrInvalidState, "invalid_action_state"}, {errors.New("private failure"), "internal_error"},
	} {
		result := actionResult(actions.Action{}, tc.err)
		data, _ := json.Marshal(result.StructuredContent)
		var body actionEnvelope
		if json.Unmarshal(data, &body) != nil || !result.IsError || body.Error == nil || body.Error.Code != tc.code || strings.Contains(string(data), "private failure") {
			t.Fatalf("invalid result: %s", data)
		}
	}
}
