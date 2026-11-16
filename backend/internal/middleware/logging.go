package middleware

import (
	"net/http"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
	"github.com/ashka0x/ai-buddy/backend/internal/httpresp"
)

func Logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := httpresp.NewResponseWriter(w)
		logger := ctxlog.FromContext(r.Context())

		defer func() {
			logger.Info(
				"http request",
				"status", rw.GetStatusCode(),
				"duration", time.Since(start),
			)
		}()

		next.ServeHTTP(rw, r)
	})
}
