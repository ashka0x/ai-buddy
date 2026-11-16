package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/ashka0x/ai-buddy/backend/internal/features/chat"
)

type listChatServiceStub struct {
	chatServiceStub
	items []chat.Conversation
}

func (s *listChatServiceStub) ListConversations(_ context.Context, user auth.User) ([]chat.Conversation, error) {
	s.calls++
	if user.ID != "u-1" {
		panic("owner must come from authentication")
	}
	return s.items, nil
}

func TestConversationListRouteAndPublicFields(t *testing.T) {
	for _, tc := range []struct {
		name, token string
		items       []chat.Conversation
		status      int
	}{
		{"anonymous", "", nil, 401},
		{"empty", "session", nil, 200},
		{"populated", "session", []chat.Conversation{{ID: "own", OwnerID: "u-1"}}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &listChatServiceStub{items: tc.items}
			router := NewRouter(historyAuthStub{}, s, http.NotFoundHandler())
			// Запрос не может выбрать другого владельца через query string.
			r := httptest.NewRequest("GET", "/api/conversations?owner_id=u-2", nil)
			if tc.token != "" {
				r.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			if w.Code != tc.status || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("incorrect conversation list response")
			}
			if tc.status == 401 {
				if s.calls != 0 {
					t.Fatal("anonymous request reached service")
				}
				return
			}
			var result struct {
				Conversations []struct {
					ID string `json:"id"`
				} `json:"conversations"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if s.calls != 1 || result.Conversations == nil || len(result.Conversations) != len(tc.items) || strings.Contains(w.Body.String(), "owner_id") {
				t.Fatal("incorrect public list or nil collection")
			}
			if len(tc.items) > 0 && result.Conversations[0].ID != "own" {
				t.Fatal("conversation ID was lost")
			}
		})
	}
}
