package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/actions"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/google/uuid"
)

type actionHTTPRepository struct {
	actions.Repository
	owned func(context.Context, string, string) (actions.Action, error)
	list  func(context.Context, string, string) ([]actions.Action, error)
}

func (r actionHTTPRepository) FindOwned(ctx context.Context, id, owner string) (actions.Action, error) {
	return r.owned(ctx, id, owner)
}
func (r actionHTTPRepository) List(ctx context.Context, owner, conversation string) ([]actions.Action, error) {
	return r.list(ctx, owner, conversation)
}

type confirmHTTPFunc func(context.Context, auth.User, string) (agentclient.Response, error)

func (f confirmHTTPFunc) ConfirmAction(ctx context.Context, u auth.User, id string) (agentclient.Response, error) {
	return f(ctx, u, id)
}

func TestActionReadAndListPreserveScopeAndHidePrivateFields(t *testing.T) {
	id, conversation := uuid.NewString(), uuid.NewString()
	a := actions.Action{ID: id, OwnerID: "u-1", ConversationID: conversation, Kind: actions.CreateLeaveKind, Args: json.RawMessage(`{"private":"secret"}`), PublicArgs: json.RawMessage(`{"date":"2099-12-01"}`), Status: actions.Done, Result: json.RawMessage(`{"status":"submitted"}`)}
	for _, tc := range []struct {
		name    string
		list    bool
		failure error
		status  int
	}{
		{"read", false, nil, 200}, {"list", true, nil, 200}, {"read foreign", false, apperr.ErrNotFound, 404}, {"list foreign", true, apperr.ErrNotFound, 404}, {"read unavailable", false, errors.New("private storage error"), 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			repo := actionHTTPRepository{owned: func(_ context.Context, gotID, owner string) (actions.Action, error) {
				calls++
				if gotID != id || owner != "u-1" {
					t.Fatal("lost owner scope")
				}
				return a, tc.failure
			}, list: func(_ context.Context, owner, conv string) ([]actions.Action, error) {
				calls++
				if owner != "u-1" || conv != conversation {
					t.Fatal("lost conversation scope")
				}
				return []actions.Action{a}, tc.failure
			}}
			h := ActionHandler{actions: actions.NewService(repo, nil, time.Second)}
			r := httptest.NewRequest("GET", "/", nil)
			r.SetPathValue("action_id", id)
			r.SetPathValue("id", conversation)
			r = r.WithContext(auth.WithUser(r.Context(), auth.User{ID: "u-1", Role: "intern"}))
			w := httptest.NewRecorder()
			if tc.list {
				h.List(w, r)
			} else {
				h.Get(w, r)
			}
			if w.Code != tc.status || calls != 1 || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status=%d calls=%d", w.Code, calls)
			}
			for _, private := range []string{"secret", "private", "owner_id", "conversation_id"} {
				if strings.Contains(w.Body.String(), private) {
					t.Fatal("private data exposed")
				}
			}
			if tc.status == 200 && !strings.Contains(w.Body.String(), "submitted") {
				t.Fatal("saved result absent")
			}
		})
	}
	t.Run("empty list is array", func(t *testing.T) {
		h := ActionHandler{actions: actions.NewService(actionHTTPRepository{list: func(context.Context, string, string) ([]actions.Action, error) { return nil, nil }}, nil, time.Second)}
		r := httptest.NewRequest("GET", "/", nil)
		r.SetPathValue("id", conversation)
		r = r.WithContext(auth.WithUser(r.Context(), auth.User{ID: "u-1", Role: "intern"}))
		w := httptest.NewRecorder()
		h.List(w, r)
		if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"actions":[]}` {
			t.Fatal(w.Body.String())
		}
	})
}

func TestActionEndpointsRequireAuthentication(t *testing.T) {
	h := ActionHandler{}
	for _, handler := range []http.HandlerFunc{h.Get, h.List, h.Confirm} {
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest("POST", "/", nil))
		if w.Code != 401 {
			t.Fatalf("status=%d", w.Code)
		}
	}
}

func TestActionConfirmRejectsBodyAndPropagatesOutcome(t *testing.T) {
	id := uuid.NewString()
	for _, tc := range []struct {
		name, body     string
		missingService bool
		failure        error
		status, calls  int
	}{
		{name: "success", status: 200, calls: 1},
		{name: "object", body: `{}`, status: 400},
		{name: "replacement args", body: `{"date":"2099-12-01"}`, status: 400},
		{name: "whitespace", body: " ", status: 400},
		{name: "missing service", missingService: true, status: 503},
		{name: "foreign", failure: apperr.ErrNotFound, status: 404, calls: 1},
		{name: "expired", failure: actions.ErrExpired, status: 409, calls: 1},
		{name: "unavailable", failure: apperr.ErrUnavailable, status: 503, calls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			h := ActionHandler{chat: confirmHTTPFunc(func(_ context.Context, u auth.User, gotID string) (agentclient.Response, error) {
				calls++
				if u.ID != "u-1" || gotID != id {
					t.Fatal("untrusted confirmation input")
				}
				return agentclient.Response{RequestID: uuid.NewString(), Reply: "Заявка отправлена", Actions: []agentclient.Action{{ID: id, Status: "done"}}, Sources: []agentclient.Source{}}, tc.failure
			})}
			if tc.missingService {
				h.chat = nil
			}
			r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
			r.SetPathValue("action_id", id)
			r = r.WithContext(auth.WithUser(r.Context(), auth.User{ID: "u-1", Role: "intern"}))
			w := httptest.NewRecorder()
			h.Confirm(w, r)
			if w.Code != tc.status || calls != tc.calls {
				t.Fatalf("status=%d calls=%d body=%s", w.Code, calls, w.Body.String())
			}
			if tc.status == 200 && !strings.Contains(w.Body.String(), `"status":"done"`) {
				t.Fatal("confirmation card missing")
			}
		})
	}
}
