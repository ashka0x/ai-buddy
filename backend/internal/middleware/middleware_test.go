package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
	"github.com/google/uuid"
)

func TestRequestContextAndAccessLog(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	var id string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id = ctxlog.RequestID(r.Context())
		ctxlog.FromContext(r.Context()).Info("inside handler")
		w.WriteHeader(http.StatusCreated)
	})
	req := httptest.NewRequest(http.MethodGet, "/example?token=do-not-log", nil)
	req.Header.Set("X-Request-ID", "untrusted-client-id")
	req.Header.Set("Authorization", "Bearer do-not-log")
	rr := httptest.NewRecorder()
	RequestID(logger)(Logging(handler)).ServeHTTP(rr, req)
	if len(id) != 36 || id == "untrusted-client-id" || rr.Header().Get("X-Request-ID") != id {
		t.Fatalf("invalid request ID propagation: %q", id)
	}
	if rr.Code != http.StatusCreated || strings.Contains(output.String(), "do-not-log") {
		t.Fatalf("unexpected response or sensitive log: %d %s", rr.Code, output.String())
	}
	decoder := json.NewDecoder(&output)
	for i := 0; i < 2; i++ {
		var entry map[string]any
		if err := decoder.Decode(&entry); err != nil {
			t.Fatal(err)
		}
		if entry["request_id"] != id || entry["path"] != "/example" {
			t.Fatalf("missing correlation fields: %+v", entry)
		}
		if i == 1 && entry["status"] != float64(http.StatusCreated) {
			t.Fatalf("wrong access log status: %+v", entry)
		}
	}
}

func TestRequestIDPreservesValidUUID(t *testing.T) {
	want := uuid.NewString()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Request-ID", want)
	rr := httptest.NewRecorder()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	RequestID(logger)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if got := ctxlog.RequestID(r.Context()); got != want {
			t.Fatalf("valid incoming ID was replaced: %q", got)
		}
	})).ServeHTTP(rr, req)
	if rr.Header().Get("X-Request-ID") != want {
		t.Fatal("response does not carry incoming ID")
	}
}

func TestRecoverNormalizesWrappedAbort(t *testing.T) {
	rr := httptest.NewRecorder()
	defer func() {
		if value := recover(); value != http.ErrAbortHandler {
			t.Fatalf("expected exact net/http sentinel, got %v", value)
		}
		if rr.Body.Len() != 0 {
			t.Fatal("abort must not become a JSON error response")
		}
	}()
	Recover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(fmt.Errorf("stream aborted: %w", http.ErrAbortHandler))
	})).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
}

// Проверяем независимость Recover от конкретного httpresp.ResponseWriter.
type alternateWriter struct {
	*httptest.ResponseRecorder
}

func (w *alternateWriter) Written() bool { return true }

func TestRecoverUsesWrittenTrackerInterface(t *testing.T) {
	rr := httptest.NewRecorder()
	rr.WriteHeader(http.StatusAccepted)
	w := &alternateWriter{ResponseRecorder: rr}
	ctx := ctxlog.WithLogger(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
	defer func() {
		if value := recover(); value != http.ErrAbortHandler {
			t.Fatalf("expected abort for alternate writer, got %v", value)
		}
		if rr.Code != http.StatusAccepted || rr.Body.Len() != 0 {
			t.Fatal("recovery corrupted an already started response")
		}
	}()
	Recover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("cannot change committed headers")
	})).ServeHTTP(w, req)
}

func TestRecoverBeforeWrite(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("internal details") })
	rr := httptest.NewRecorder()
	RequestID(logger)(Logging(Recover(h))).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
	if rr.Code != http.StatusInternalServerError || strings.Contains(rr.Body.String(), "internal details") {
		t.Fatalf("unsafe panic response: %d %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), rr.Header().Get("X-Request-ID")) {
		t.Fatal("missing error correlation ID")
	}
}

func TestSSEFlushAndPanicAfterWrite(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Fatal(err)
		}
		panic("cannot append a JSON error to the stream")
	})
	rr := httptest.NewRecorder()
	defer func() {
		if value := recover(); value != http.ErrAbortHandler {
			t.Fatalf("expected stream abort, got %v", value)
		}
		if !rr.Flushed || rr.Code != http.StatusOK || rr.Body.Len() != 0 {
			t.Fatalf("stream was corrupted: %+v", rr)
		}
	}()
	RequestID(logger)(Logging(Recover(h))).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
}

func TestCORSPreflight(t *testing.T) {
	for _, test := range []struct {
		origin string
		status int
	}{
		{"http://localhost:5173", http.StatusNoContent},
		{"https://untrusted.example", http.StatusForbidden},
	} {
		t.Run(test.origin, func(t *testing.T) {
			called := false
			h := CORS([]string{"http://localhost:5173"})(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				called = true
			}))
			req := httptest.NewRequest(http.MethodOptions, "/api/chat", nil)
			req.Header.Set("Origin", test.origin)
			req.Header.Set("Access-Control-Request-Method", "POST")
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			if rr.Code != test.status || called {
				t.Fatalf("unexpected preflight: status=%d called=%v", rr.Code, called)
			}
		})
	}
}
