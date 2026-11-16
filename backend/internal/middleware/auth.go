package middleware

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/ashka0x/ai-buddy/backend/internal/httpresp"
)

type Authenticator interface {
	Authenticate(ctx context.Context, token string) (auth.User, error)
}

func BearerToken(r *http.Request) string {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return ""
	}

	parts := strings.Fields(values[0])
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}

	return parts[1]
}

func Authenticate(service Authenticator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")

			user, err := service.Authenticate(r.Context(), BearerToken(r))
			if err != nil {
				if errors.Is(err, apperr.ErrUnauthorized) {
					w.Header().Set("WWW-Authenticate", "Bearer")
				}

				httpresp.RespondError(
					r.Context(), w, err, "authentication required",
				)
				return
			}

			ctx := auth.WithUser(r.Context(), user)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
