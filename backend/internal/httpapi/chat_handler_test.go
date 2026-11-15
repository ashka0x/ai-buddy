package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/ashka0x/ai-buddy/backend/internal/features/chat"
)

type chatServiceStub struct {
	calls int
	err   error
}

func (s *chatServiceStub) SendStream(ctx context.Context, user auth.User, id, text string, emit func(agentclient.StatusEvent) error) (agentclient.Response, error) {
	if err := emit(agentclient.StatusEvent{Version: "1", RequestID: ctxlog.RequestID(ctx), Stage: "accepted"}); err != nil {
		return agentclient.Response{}, err
	}
	return s.Send(ctx, user, id, text)
}

func (s *chatServiceStub) ListConversations(_ context.Context, user auth.User) ([]chat.Conversation, error) {
	s.calls++
	if user.ID != "u-1" {
		panic("untrusted conversation list owner")
	}
	return []chat.Conversation{}, s.err
}

func (s *chatServiceStub) History(_ context.Context, user auth.User, id string) ([]chat.Message, error) {
	s.calls++
	if user.ID != "u-1" || id != "conversation" {
		panic("untrusted history input mapping")
	}
	return []chat.Message{{ID: 1, Role: "user", Content: "previous question"}}, s.err
}

func (s *chatServiceStub) CreateConversation(_ context.Context, user auth.User) (chat.Conversation, error) {
	s.calls++
	return chat.Conversation{ID: "conversation", OwnerID: user.ID}, s.err
}
func (s *chatServiceStub) Send(ctx context.Context, user auth.User, id, text string) (agentclient.Response, error) {
	s.calls++
	if user.ID != "u-1" || id != "conversation" || text != "hello" {
		panic("untrusted input mapping")
	}
	return agentclient.Response{RequestID: ctxlog.RequestID(ctx), Reply: "answer", Sources: []agentclient.Source{}}, s.err
}

func TestChatHandlerSendAndCreate(t *testing.T) {
	for _, tc := range []struct {
		name, body, media string
		authorized        bool
		failure           error
		status            int
		code              string
	}{
		{"success", `{"message":"hello"}`, "application/json", true, nil, 200, ""},
		{"unauthenticated", `{"message":"hello"}`, "application/json", false, nil, 401, "unauthorized"},
		{"extra identity", `{"message":"hello","user_id":"u-2"}`, "application/json", true, nil, 400, "invalid_argument"},
		{"trailing object", `{"message":"hello"}{}`, "application/json", true, nil, 400, "invalid_argument"},
		{"wrong media", `{"message":"hello"}`, "text/plain", true, nil, 400, "invalid_argument"},
		{"oversize", `{"message":"hello"}` + strings.Repeat(" ", 1<<20), "application/json", true, nil, 413, "payload_too_large"},
		{"busy", `{"message":"hello"}`, "application/json", true, chat.ErrConversationBusy, 409, "conversation_busy"},
		{"timeout", `{"message":"hello"}`, "application/json", true, context.DeadlineExceeded, 504, "request_timeout"},
		{"unavailable", `{"message":"hello"}`, "application/json", true, apperr.ErrUnavailable, 503, "service_unavailable"},
		{"foreign", `{"message":"hello"}`, "application/json", true, apperr.ErrNotFound, 404, "not_found"},
		{"internal", `{"message":"hello"}`, "application/json", true, errors.New("private database info"), 500, "internal_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &chatServiceStub{err: tc.failure}
			h := NewChatHandler(s)
			r := httptest.NewRequest("POST", "/api/conversations/conversation/messages", strings.NewReader(tc.body))
			r.SetPathValue("id", "conversation")
			r.Header.Set("Content-Type", tc.media)
			ctx := ctxlog.WithRequestID(r.Context(), "request-id")
			if tc.authorized {
				ctx = auth.WithUser(ctx, auth.User{ID: "u-1"})
			}
			w := httptest.NewRecorder()
			h.Send(w, r.WithContext(ctx))
			if w.Code != tc.status {
				t.Fatalf("status %d, want %d", w.Code, tc.status)
			}
			if strings.Contains(w.Body.String(), "private database info") {
				t.Fatal("internal error exposed")
			}
			var body struct {
				RequestID string `json:"request_id"`
				Error     *struct {
					Code string `json:"code"`
				}
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if tc.code != "" && (body.Error == nil || body.Error.Code != tc.code) {
				t.Fatalf("wrong code: %s", w.Body.String())
			}
			if body.RequestID != "request-id" {
				t.Fatal("correlation ID lost")
			}
			if tc.status < 400 && s.calls != 1 {
				t.Fatal("service not called")
			}
			if tc.status == 400 || tc.status == 401 || tc.status == 413 {
				if s.calls != 0 {
					t.Fatal("invalid request reached service")
				}
			}
		})
	}
	s := &chatServiceStub{}
	r := httptest.NewRequest("POST", "/api/conversations", nil)
	r = r.WithContext(auth.WithUser(r.Context(), auth.User{ID: "u-1"}))
	w := httptest.NewRecorder()
	NewChatHandler(s).CreateConversation(w, r)
	if w.Code != 201 || strings.Contains(w.Body.String(), "owner_id") {
		t.Fatal("invalid create response")
	}
}
