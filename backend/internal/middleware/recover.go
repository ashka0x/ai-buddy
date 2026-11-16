package middleware

import (
	"errors"
	"net/http"
	"runtime/debug"

	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
	"github.com/ashka0x/ai-buddy/backend/internal/httpresp"
)

type writtenTracker interface {
	Written() bool
}

func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if value := recover(); value != nil {
				if err, ok := value.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					// net/http распознаёт именно sentinel, не его обёртку.
					panic(http.ErrAbortHandler)
				}
				logger := ctxlog.FromContext(r.Context())
				logger.Error("panic recovered", "panic", value, "stack", string(debug.Stack()))
				// Отправленные заголовки изменить нельзя, особенно в SSE.
				// net/http оборвёт незавершённый ответ без второго статуса.
				if rw, ok := w.(writtenTracker); ok && rw.Written() {
					panic(http.ErrAbortHandler)
				}
				if err := httpresp.RespondJSON(
					w,
					http.StatusInternalServerError,
					httpresp.ErrorResponse{
						RequestID: ctxlog.RequestID(r.Context()),
						Error: httpresp.ErrorBody{
							Code: "internal_error", Message: "internal server error", Retryable: false,
						},
					},
				); err != nil {
					logger.Error("write panic response", "error", err)
					panic(http.ErrAbortHandler)
				}
			}
		}()
		next.ServeHTTP(w, r)
	})
}
