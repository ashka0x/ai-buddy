package middleware

import (
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
)

const requestIDHeader = "X-Request-ID"

func RequestID(baseLogger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestID := r.Header.Get(requestIDHeader)
			if len(requestID) != 36 || uuid.Validate(requestID) != nil {
				requestID = uuid.NewString()
			}
			w.Header().Set(requestIDHeader, requestID)

			logger := baseLogger.With(
				"request_id", requestID,
				"method", r.Method,
				"path", r.URL.Path,
			)

			ctx := ctxlog.WithLogger(r.Context(), logger)
			ctx = ctxlog.WithRequestID(ctx, requestID)

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
