package httpresp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
	"github.com/ashka0x/ai-buddy/backend/internal/httpresp"
)

func TestRespondError(t *testing.T) {
	for _, tt := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"not found", apperr.ErrNotFound, 404, "not_found"},
		{"invalid arguments", apperr.ErrInvalidArgument, 400, "invalid_argument"},
		{"conflict", apperr.ErrConflict, 409, "conflict"},
		{"unauthorized", apperr.ErrUnauthorized, 401, "unauthorized"},
		{"forbidden", apperr.ErrForbidden, 403, "permission_denied"},
		{"method", apperr.ErrMethodNotAllowed, 405, "method_not_allowed"},
		{"internal", errors.New("private database details"), 500, "internal_error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := ctxlog.WithLogger(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))
			ctx = ctxlog.WithRequestID(ctx, "test-request-id")
			rr := httptest.NewRecorder()
			// Проверяем именно обёрнутые sentinel-ошибки.
			httpresp.RespondError(ctx, rr, fmt.Errorf("operation: %w", tt.err), "public message")
			var body httpresp.ErrorResponse
			if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if rr.Code != tt.status || body.Error.Code != tt.code || body.RequestID != "test-request-id" {
				t.Fatalf("wrong error response: status=%d body=%+v", rr.Code, body)
			}
			if tt.status == 500 && body.Error.Message != "internal server error" {
				t.Fatal("internal error must have a generic public message")
			}
			if strings.Contains(rr.Body.String(), "private database details") {
				t.Fatal("internal details leaked into response")
			}
		})
	}
}

func TestRespondJSONDoesNotCommitHeadersWhenEncodingFails(t *testing.T) {
	rr := httptest.NewRecorder()
	w := httpresp.NewResponseWriter(rr)
	if err := httpresp.RespondJSON(w, http.StatusOK, make(chan int)); err == nil {
		t.Fatal("expected unsupported JSON type error")
	}
	if w.Written() || rr.Body.Len() != 0 || rr.Header().Get("Content-Type") != "" {
		t.Fatal("failed encoding must leave response uncommitted")
	}
}

type failingWriter struct {
	header http.Header
	err    error
}

func (w *failingWriter) Header() http.Header { return w.header }
func (w *failingWriter) WriteHeader(int)     {}
func (w *failingWriter) Write([]byte) (int, error) {
	return 0, w.err
}

func TestRespondJSONReturnsWriteError(t *testing.T) {
	want := errors.New("connection closed")
	w := &failingWriter{header: make(http.Header), err: want}
	err := httpresp.RespondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	if !errors.Is(err, want) {
		t.Fatalf("write error lost: %v", err)
	}
}
