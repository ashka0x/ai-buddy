package httpapi

import (
	"net/http"

	"github.com/ashka0x/ai-buddy/backend/internal/middleware"
)

func NewRouter(authService AuthService, chatService ChatService, mcpHandler http.Handler) *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", health)

	mux.Handle("/mcp", mcpHandler)

	handler := &AuthHandler{service: authService}
	protected := middleware.Authenticate(authService)

	mux.HandleFunc("POST /api/auth/login", handler.Login)
	mux.HandleFunc("POST /api/auth/logout", handler.Logout)

	mux.Handle(
		"GET /api/auth/me", protected(http.HandlerFunc(handler.Me)),
	)

	chatHandler := NewChatHandler(chatService)
	mux.Handle(
		"POST /api/conversations", protected(http.HandlerFunc(chatHandler.CreateConversation)),
	)
	mux.Handle(
		"POST /api/conversations/{id}/messages", protected(http.HandlerFunc(chatHandler.Send)),
	)
	mux.Handle(
		"GET /api/conversations/{id}/messages", protected(http.HandlerFunc(chatHandler.History)),
	)
	mux.Handle(
		"GET /api/conversations", protected(http.HandlerFunc(chatHandler.ListConversations)),
	)

	mux.Handle(
		"POST /api/conversations/{id}/messages/stream",
		protected(http.HandlerFunc(chatHandler.SendStream)),
	)

	return mux
}
