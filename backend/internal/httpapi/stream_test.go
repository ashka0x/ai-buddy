package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/ashka0x/ai-buddy/backend/internal/features/chat"
	"github.com/ashka0x/ai-buddy/backend/internal/middleware"
)

type streamServiceStub struct {
	chatServiceStub
	stream               func(context.Context, func(agentclient.StatusEvent) error) (agentclient.Response, error)
	user                 auth.User
	conversationID, text string
	streamCalls          int
}

func (s *streamServiceStub) SendStream(ctx context.Context, user auth.User, conversationID, text string, emit func(agentclient.StatusEvent) error) (agentclient.Response, error) {
	s.user, s.conversationID, s.text = user, conversationID, text
	s.streamCalls++
	return s.stream(ctx, emit)
}

func streamRequest(ctx context.Context) *http.Request {
	r := httptest.NewRequest("POST", "/api/conversations/conversation/messages/stream", strings.NewReader(`{"message":"hello"}`))
	r.Header.Set("Content-Type", "application/json")
	r.SetPathValue("id", "conversation")
	ctx = auth.WithUser(ctx, auth.User{ID: "u-1"})
	ctx = ctxlog.WithRequestID(ctx, "run-1")
	return r.WithContext(ctx)
}

func streamStatus(emit func(agentclient.StatusEvent) error) error {
	return emit(agentclient.StatusEvent{Version: "1", RequestID: "run-1", Stage: "accepted"})
}

func TestStreamHTTPJSONErrorsBeforeOpening(t *testing.T) {
	for _, tc := range []struct {
		failure error
		status  int
	}{
		{apperr.ErrNotFound, 404}, {apperr.ErrInvalidArgument, 400},
		{chat.ErrConversationBusy, 409}, {apperr.ErrUnavailable, 503},
	} {
		s := &streamServiceStub{stream: func(context.Context, func(agentclient.StatusEvent) error) (agentclient.Response, error) {
			return agentclient.Response{}, tc.failure
		}}
		w := httptest.NewRecorder()
		NewChatHandler(s).SendStream(w, streamRequest(context.Background()))
		if w.Code != tc.status || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") || strings.Contains(w.Body.String(), "event:") {
			t.Fatal("pre-stream failure opened an SSE response")
		}
	}
}

func TestStreamHTTPExactlyOneTerminalAndMiddlewareFlush(t *testing.T) {
	for _, fail := range []bool{false, true} {
		s := &streamServiceStub{stream: func(_ context.Context, emit func(agentclient.StatusEvent) error) (agentclient.Response, error) {
			if err := streamStatus(emit); err != nil {
				return agentclient.Response{}, err
			}
			if fail {
				return agentclient.Response{}, errors.New("private upstream information")
			}
			return agentclient.Response{RequestID: "run-1", Reply: "answer", Sources: []agentclient.Source{}}, nil
		}}
		w := httptest.NewRecorder()
		h := middleware.Logging(http.HandlerFunc(NewChatHandler(s).SendStream))
		h.ServeHTTP(w, streamRequest(context.Background()))
		body := w.Body.String()
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") || !w.Flushed ||
			w.Header().Get("Cache-Control") != "no-cache" || w.Header().Get("X-Accel-Buffering") != "no" {
			t.Fatal("invalid SSE response headers or missing flush")
		}
		if strings.Count(body, "event: final\n")+strings.Count(body, "event: error\n") != 1 || strings.Contains(body, "private upstream information") {
			t.Fatal("terminal count or error sanitization is incorrect")
		}
		if fail != strings.Contains(body, "event: error\n") {
			t.Fatal("incorrect terminal type")
		}
	}
}

type pingWriter struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w *pingWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(p)
	if strings.Contains(string(p), ": ping\n\n") {
		w.cancel()
	}
	return n, err
}

func TestStreamHeartbeatAndCancellationStopWorker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	finished := make(chan struct{})
	s := &streamServiceStub{stream: func(ctx context.Context, emit func(agentclient.StatusEvent) error) (agentclient.Response, error) {
		defer close(finished)
		if err := streamStatus(emit); err != nil {
			return agentclient.Response{}, err
		}
		<-ctx.Done()
		return agentclient.Response{}, ctx.Err()
	}}
	w := &pingWriter{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	r := streamRequest(ctx)
	NewChatHandler(s).serveStream(w, r, auth.User{ID: "u-1"}, "hello", time.Millisecond)
	if !strings.Contains(w.Body.String(), ": ping\n\n") {
		t.Fatal("idle stream had no heartbeat")
	}
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("stream worker leaked after cancellation")
	}
}

func TestStreamWorkerPanicBecomesSafeError(t *testing.T) {
	s := &streamServiceStub{stream: func(_ context.Context, emit func(agentclient.StatusEvent) error) (agentclient.Response, error) {
		if err := streamStatus(emit); err != nil {
			return agentclient.Response{}, err
		}
		panic("private panic text")
	}}
	ctx := ctxlog.WithLogger(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	NewChatHandler(s).SendStream(w, streamRequest(ctx))
	if strings.Count(w.Body.String(), "event: error\n") != 1 || strings.Contains(w.Body.String(), "private panic text") {
		t.Fatal("worker panic was not safely converted to an error")
	}
}

func TestStreamRouteAuthenticatesAndRejectsUntrustedInput(t *testing.T) {
	for _, tc := range []struct {
		name, token, body, media string
		failure                  error
		status, calls            int
	}{
		{"success", "session", `{"message":"hello"}`, "application/json", nil, 200, 1},
		{"no session", "", `{"message":"hello"}`, "application/json", nil, 401, 0},
		{"run token is not a session", "run-token", `{"message":"hello"}`, "application/json", nil, 401, 0},
		{"forged identity", "session", `{"message":"hello","user_id":"u-2"}`, "application/json", nil, 400, 0},
		{"trailing JSON", "session", `{"message":"hello"}{}`, "application/json", nil, 400, 0},
		{"wrong content type", "session", `{"message":"hello"}`, "text/plain", nil, 400, 0},
		{"oversize body", "session", `{"message":"hello"}` + strings.Repeat(" ", 1<<20), "application/json", nil, 413, 0},
		{"foreign conversation", "session", `{"message":"hello"}`, "application/json", apperr.ErrNotFound, 404, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &streamServiceStub{stream: func(_ context.Context, emit func(agentclient.StatusEvent) error) (agentclient.Response, error) {
				if tc.failure != nil {
					return agentclient.Response{}, tc.failure
				}
				if err := streamStatus(emit); err != nil {
					return agentclient.Response{}, err
				}
				return agentclient.Response{RequestID: "run-1", Reply: "answer", Sources: []agentclient.Source{}}, nil
			}}
			r := httptest.NewRequest("POST", "/api/conversations/conversation/messages/stream", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", tc.media)
			if tc.token != "" {
				r.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			NewRouter(historyAuthStub{}, s, http.NotFoundHandler()).ServeHTTP(w, r)
			if w.Code != tc.status || s.streamCalls != tc.calls {
				t.Fatalf("status/calls = %d/%d, want %d/%d; body: %s", w.Code, s.streamCalls, tc.status, tc.calls, w.Body.String())
			}
			if tc.calls != 0 && (s.user.ID != "u-1" || s.conversationID != "conversation" || s.text != "hello") {
				t.Fatalf("incorrect trusted request mapping: user=%q conversation=%q message=%q", s.user.ID, s.conversationID, s.text)
			}
			if tc.status != 200 && strings.Contains(w.Body.String(), "event:") {
				t.Fatal("rejected request opened an SSE response")
			}
		})
	}
}

type brokenStreamWriter struct {
	*httptest.ResponseRecorder
	failure error
}

func (w *brokenStreamWriter) Write([]byte) (int, error) { return 0, w.failure }

func TestStreamWriteFailureCancelsWorker(t *testing.T) {
	finished := make(chan struct{})
	s := &streamServiceStub{stream: func(ctx context.Context, emit func(agentclient.StatusEvent) error) (agentclient.Response, error) {
		defer close(finished)
		if err := streamStatus(emit); err != nil {
			return agentclient.Response{}, err
		}
		<-ctx.Done()
		return agentclient.Response{}, ctx.Err()
	}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	w := &brokenStreamWriter{ResponseRecorder: httptest.NewRecorder(), failure: io.ErrClosedPipe}
	NewChatHandler(s).SendStream(w, streamRequest(ctx))
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("failed write left the agent worker running")
	}
	if ctx.Err() != nil {
		t.Fatal("worker stopped only because the outer deadline elapsed")
	}
}
