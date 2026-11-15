package httpapi

import (
	"net/http"

	"github.com/ashka0x/ai-buddy/backend/internal/middleware"
)

func NewRouter(authService AuthService) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", health)

	handler := &AuthHandler{service: authService}
	protected := middleware.Authenticate(authService)

	mux.HandleFunc("POST /api/auth/login", handler.Login)
	mux.Handle(
		"GET /api/auth/me", protected(http.HandlerFunc(handler.Me)),
	)
	mux.HandleFunc("POST /api/auth/logout", handler.Logout)

	return mux
}
