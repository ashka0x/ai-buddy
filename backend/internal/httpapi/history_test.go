package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
)

type historyAuthStub struct{}

func (historyAuthStub) Login(context.Context, string, string) (auth.LoginResult, error) {
	panic("unexpected login call")
}
func (historyAuthStub) Logout(context.Context, string) error { panic("unexpected logout call") }
func (historyAuthStub) Authenticate(_ context.Context, token string) (auth.User, error) {
	if token != "session" {
		return auth.User{}, apperr.ErrUnauthorized
	}
	return auth.User{ID: "u-1"}, nil
}

func TestHistoryRouteRequiresSessionAndMapsOwnerFailure(t *testing.T) {
	for _, tc := range []struct {
		name, token string
		failure     error
		status      int
		calls       int
	}{
		{"success", "session", nil, 200, 1},
		{"no session", "", nil, 401, 0},
		{"run token cannot replace session", "run-token", nil, 401, 0},
		{"foreign or missing", "session", apperr.ErrNotFound, 404, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &chatServiceStub{err: tc.failure}
			router := NewRouter(historyAuthStub{}, s, http.NotFoundHandler())
			r := httptest.NewRequest("GET", "/api/conversations/conversation/messages", nil)
			if tc.token != "" {
				r.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			if w.Code != tc.status || s.calls != tc.calls {
				t.Fatalf("status/calls = %d/%d, want %d/%d", w.Code, s.calls, tc.status, tc.calls)
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("history response may be cached")
			}
			if tc.status == 200 {
				var result struct {
					Messages []struct {
						ID      int64  `json:"id"`
						Role    string `json:"role"`
						Content string `json:"content"`
					} `json:"messages"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				if len(result.Messages) != 1 || result.Messages[0].Content != "previous question" {
					t.Fatal("incorrect public history")
				}
			}
		})
	}
}
