package httpapi

import (
	"net/http"

	"github.com/ashka0x/ai-buddy/backend/internal/features/actions"
	"github.com/ashka0x/ai-buddy/backend/internal/middleware"
)

func NewRouter(authService AuthService, chatService ChatService, mcpHandler http.Handler, actionServices ...*actions.Service) *http.ServeMux {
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

	if len(actionServices) > 0 && actionServices[0] != nil {
		actionHandler := &ActionHandler{actions: actionServices[0]}
		if confirmer, ok := chatService.(ActionConfirmer); ok {
			actionHandler.chat = confirmer
		}
		mux.Handle("GET /api/actions/{action_id}", protected(http.HandlerFunc(actionHandler.Get)))
		mux.Handle("POST /api/actions/{action_id}/confirm", protected(http.HandlerFunc(actionHandler.Confirm)))
		mux.Handle("GET /api/conversations/{id}/actions", protected(http.HandlerFunc(actionHandler.List)))
	}
	return mux
}
