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

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
)

type authHTTPStub struct {
	login        func(context.Context, string, string) (auth.LoginResult, error)
	authenticate func(context.Context, string) (auth.User, error)
	logout       func(context.Context, string) error
}

func (s authHTTPStub) Login(ctx context.Context, login, password string) (auth.LoginResult, error) {
	return s.login(ctx, login, password)
}
func (s authHTTPStub) Authenticate(ctx context.Context, token string) (auth.User, error) {
	return s.authenticate(ctx, token)
}
func (s authHTTPStub) Logout(ctx context.Context, token string) error { return s.logout(ctx, token) }

func TestLoginHTTPValidationAndServiceErrors(t *testing.T) {
	for _, tc := range []struct {
		name, body, media string
		failure           error
		status, calls     int
	}{
		{"success", `{"login":"intern1","password":"synthetic-password"}`, "application/json; charset=utf-8", nil, 200, 1},
		{"wrong media", `{}`, "text/plain", nil, 400, 0},
		{"malformed", `{`, "application/json", nil, 400, 0},
		{"unknown identity", `{"user_id":"u-2"}`, "application/json", nil, 400, 0},
		{"second object", `{} {}`, "application/json", nil, 400, 0},
		{"trailing garbage", `{} x`, "application/json", nil, 400, 0},
		{"oversize", `{"password":"` + strings.Repeat("x", 17<<10) + `"}`, "application/json", nil, 413, 0},
		{"wrong password", `{"login":"intern1","password":"synthetic-password"}`, "application/json", apperr.ErrUnauthorized, 401, 1},
		{"outage", `{"login":"intern1","password":"synthetic-password"}`, "application/json", apperr.ErrUnavailable, 503, 1},
		{"internal", `{"login":"intern1","password":"synthetic-password"}`, "application/json", errors.New("private database diagnostic"), 500, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			expiry := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
			h := NewAuthHandler(authHTTPStub{login: func(_ context.Context, login, password string) (auth.LoginResult, error) {
				calls++
				if login != "intern1" || password != "synthetic-password" {
					t.Fatal("credentials changed")
				}
				return auth.LoginResult{AccessToken: "synthetic-token", ExpiresAt: expiry, User: auth.User{ID: "u-1", Role: "intern"}}, tc.failure
			}})
			r := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", tc.media)
			w := httptest.NewRecorder()
			h.Login(w, r)
			if w.Code != tc.status || calls != tc.calls || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status=%d calls=%d headers=%v", w.Code, calls, w.Header())
			}
			if strings.Contains(w.Body.String(), "synthetic-password") || strings.Contains(w.Body.String(), "private database diagnostic") {
				t.Fatal("private data exposed")
			}
			if tc.status == 401 && w.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatal("missing bearer challenge")
			}
			if tc.status == 200 {
				var result struct {
					AccessToken string         `json:"access_token"`
					TokenType   string         `json:"token_type"`
					ExpiresAt   time.Time      `json:"expires_at"`
					User        map[string]any `json:"user"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				if result.AccessToken != "synthetic-token" || result.TokenType != "Bearer" || !result.ExpiresAt.Equal(expiry) || len(result.User) != 3 || result.User["id"] != "u-1" || result.User["role"] != "intern" || result.User["team_id"] != nil {
					t.Fatal("incorrect public login response", w.Body.String())
				}
			}
		})
	}
}

func TestAuthRoutesUseSessionIdentityAndLogout(t *testing.T) {
	active := true
	stub := authHTTPStub{
		authenticate: func(_ context.Context, token string) (auth.User, error) {
			if token != "session-token" || !active {
				return auth.User{}, apperr.ErrUnauthorized
			}
			return auth.User{ID: "u-1", Role: "intern"}, nil
		},
		logout: func(_ context.Context, token string) error {
			if token != "session-token" {
				t.Fatal("wrong session revoked")
			}
			active = false
			return nil
		},
	}
	router := NewRouter(stub, &chatServiceStub{}, http.NotFoundHandler())
	for _, step := range []struct {
		method, path, token string
		status              int
	}{
		{"GET", "/healthz", "", 200},
		{"GET", "/api/auth/me", "", 401},
		{"GET", "/api/auth/me", "session-token", 200},
		{"POST", "/api/auth/logout", "session-token", 204},
		{"GET", "/api/auth/me", "session-token", 401},
	} {
		r := httptest.NewRequest(step.method, step.path, nil)
		if step.token != "" {
			r.Header.Set("Authorization", "Bearer "+step.token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != step.status {
			t.Fatalf("%s %s: %d", step.method, step.path, w.Code)
		}
		if step.path == "/api/auth/me" && step.status == 200 && !strings.Contains(w.Body.String(), `"id":"u-1"`) {
			t.Fatal("session identity lost")
		}
		if step.status == 204 && w.Body.Len() != 0 {
			t.Fatal("logout must have no response body")
		}
	}
	for _, failure := range []error{apperr.ErrUnauthorized, apperr.ErrUnavailable} {
		h := NewAuthHandler(authHTTPStub{logout: func(context.Context, string) error { return failure }})
		w := httptest.NewRecorder()
		h.Logout(w, httptest.NewRequest("POST", "/api/auth/logout", nil))
		want := 503
		if errors.Is(failure, apperr.ErrUnauthorized) {
			want = 401
		}
		if w.Code != want {
			t.Fatalf("logout error: %d, want %d", w.Code, want)
		}
	}
	w := httptest.NewRecorder()
	NewAuthHandler(stub).Me(w, httptest.NewRequest("GET", "/api/auth/me", nil))
	if w.Code != 401 {
		t.Fatal("me accepted missing context identity")
	}
}
