package httpapi

import (
	"context"
	"io"
	"net/http"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/actions"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
)

type ActionConfirmer interface {
	ConfirmAction(context.Context, auth.User, string) (agentclient.Response, error)
}
type ActionHandler struct {
	actions *actions.Service
	chat    ActionConfirmer
}

func (h *ActionHandler) Get(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		chatError(w, r, apperr.ErrUnauthorized)
		return
	}
	a, err := h.actions.GetOwned(r.Context(), user, r.PathValue("action_id"))
	if err != nil {
		chatError(w, r, err)
		return
	}
	writeChatJSON(w, r, 200, struct {
		Action actions.Card `json:"action"`
	}{a.Public()})
}

func (h *ActionHandler) List(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		chatError(w, r, apperr.ErrUnauthorized)
		return
	}
	stored, err := h.actions.List(r.Context(), user, r.PathValue("id"))
	if err != nil {
		chatError(w, r, err)
		return
	}
	cards := make([]actions.Card, 0, len(stored))
	for _, a := range stored {
		cards = append(cards, a.Public())
	}
	writeChatJSON(w, r, 200, struct {
		Actions []actions.Card `json:"actions"`
	}{cards})
}

// Подтверждение не принимает замену аргументов или данные пользователя.
func (h *ActionHandler) Confirm(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		chatError(w, r, apperr.ErrUnauthorized)
		return
	}
	if h.chat == nil {
		chatError(w, r, apperr.ErrUnavailable)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1)
	if body, err := io.ReadAll(r.Body); err != nil || len(body) != 0 {
		chatError(w, r, apperr.ErrInvalidArgument)
		return
	}
	response, err := h.chat.ConfirmAction(r.Context(), user, r.PathValue("action_id"))
	if err != nil {
		chatError(w, r, err)
		return
	}
	writeChatJSON(w, r, 200, struct {
		RequestID string                  `json:"request_id"`
		Reply     string                  `json:"reply"`
		Actions   []agentclient.Action    `json:"actions"`
		Sources   []agentclient.Source    `json:"sources"`
		Error     *agentclient.AgentError `json:"error"`
	}{response.RequestID, response.Reply, response.Actions, response.Sources, response.Error})
}
