package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/ashka0x/ai-buddy/backend/internal/features/chat"
	"github.com/ashka0x/ai-buddy/backend/internal/httpresp"
)

type ChatService interface {
	CreateConversation(context.Context, auth.User) (chat.Conversation, error)
	Send(context.Context, auth.User, string, string) (agentclient.Response, error)
	History(context.Context, auth.User, string) ([]chat.Message, error)
	ListConversations(context.Context, auth.User) ([]chat.Conversation, error)
	SendStream(
		context.Context,
		auth.User,
		string,
		string,
		func(agentclient.StatusEvent) error,
	) (agentclient.Response, error)
}

type ChatHandler struct {
	service ChatService
}

func NewChatHandler(service ChatService) *ChatHandler {
	return &ChatHandler{service: service}
}

func (h *ChatHandler) CreateConversation(
	w http.ResponseWriter,
	r *http.Request,
) {
	w.Header().Set("Cache-Control", "no-store")

	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		authError(w, r, apperr.ErrUnauthorized, "authentication required")
		return
	}

	conversation, err := h.service.CreateConversation(r.Context(), user)
	if err != nil {
		chatError(w, r, err)
		return
	}

	writeChatJSON(w, r, http.StatusCreated, struct {
		ID        string    `json:"id"`
		CreatedAt time.Time `json:"created_at"`
		UpdatedAt time.Time `json:"updated_at"`
	}{
		conversation.ID,
		conversation.CreatedAt,
		conversation.UpdatedAt,
	})
}

func (h *ChatHandler) Send(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		authError(w, r, apperr.ErrUnauthorized, "authentication required")
		return
	}

	message, err := readChatMessage(w, r)
	if err != nil {
		httpresp.RespondError(
			r.Context(), w, err, "invalid message request",
		)
		return
	}

	result, err := h.service.Send(
		r.Context(), user, r.PathValue("id"), message,
	)
	if err != nil {
		chatError(w, r, err)
		return
	}

	writeChatJSON(w, r, http.StatusOK, struct {
		RequestID string                  `json:"request_id"`
		Reply     string                  `json:"reply"`
		Sources   []agentclient.Source    `json:"sources"`
		Error     *agentclient.AgentError `json:"error"`
		Actions   []agentclient.Action    `json:"actions"`
	}{
		result.RequestID,
		result.Reply,
		result.Sources,
		result.Error,
		result.Actions,
	})
}

func (h *ChatHandler) History(
	w http.ResponseWriter,
	r *http.Request,
) {
	w.Header().Set("Cache-Control", "no-store")

	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		authError(w, r, apperr.ErrUnauthorized, "authentication required")
		return
	}

	history, err := h.service.History(
		r.Context(), user, r.PathValue("id"),
	)
	if err != nil {
		chatError(w, r, err)
		return
	}

	type messageResponse struct {
		ID        int64            `json:"id"`
		Role      string           `json:"role"`
		Content   string           `json:"content"`
		CreatedAt time.Time        `json:"created_at"`
		RequestID *string          `json:"request_id"`
		Sources   []chat.Source    `json:"sources"`
		Error     *chat.ReplyError `json:"error"`
	}

	messages := make([]messageResponse, 0, len(history))
	for _, message := range history {
		sources := message.Sources
		if sources == nil {
			sources = []chat.Source{}
		}
		messages = append(messages, messageResponse{
			ID:        message.ID,
			Role:      message.Role,
			Content:   message.Content,
			CreatedAt: message.CreatedAt,
			RequestID: message.RequestID,
			Sources:   sources,
			Error:     message.Error,
		})
	}

	writeChatJSON(w, r, http.StatusOK, struct {
		Messages []messageResponse `json:"messages"`
	}{
		Messages: messages,
	})
}

func (h *ChatHandler) ListConversations(
	w http.ResponseWriter,
	r *http.Request,
) {
	w.Header().Set("Cache-Control", "no-store")

	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		authError(w, r, apperr.ErrUnauthorized, "authentication required")
		return
	}

	conversations, err := h.service.ListConversations(
		r.Context(), user,
	)
	if err != nil {
		chatError(w, r, err)
		return
	}

	type conversationResponse struct {
		ID        string    `json:"id"`
		CreatedAt time.Time `json:"created_at"`
		UpdatedAt time.Time `json:"updated_at"`
	}

	result := make([]conversationResponse, 0, len(conversations))

	for _, conversation := range conversations {
		result = append(result, conversationResponse{
			ID:        conversation.ID,
			CreatedAt: conversation.CreatedAt,
			UpdatedAt: conversation.UpdatedAt,
		})
	}

	writeChatJSON(w, r, http.StatusOK, struct {
		Conversations []conversationResponse `json:"conversations"`
	}{
		Conversations: result,
	})
}

func readChatMessage(
	w http.ResponseWriter,
	r *http.Request,
) (string, error) {
	mediaType, _, err := mime.ParseMediaType(
		r.Header.Get("Content-Type"),
	)
	if err != nil || mediaType != "application/json" {
		return "", apperr.ErrInvalidArgument
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	var body struct {
		Message string `json:"message"`
	}

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	err = decoder.Decode(&body)
	if err == nil {
		if trailing := decoder.Decode(new(any)); trailing != io.EOF {
			if trailing == nil {
				trailing = apperr.ErrInvalidArgument
			}
			err = trailing
		}
	}

	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return "", apperr.ErrPayloadTooLarge
		}
		return "", apperr.ErrInvalidArgument
	}

	return body.Message, nil
}

func chatError(
	w http.ResponseWriter,
	r *http.Request,
	err error,
) {
	if errors.Is(err, context.Canceled) && r.Context().Err() != nil {
		return
	}

	var status int
	var code, message string
	var retryable bool

	switch {
	case errors.Is(err, chat.ErrConversationBusy):
		status = http.StatusConflict
		code = "conversation_busy"
		message = "conversation is busy"

	case errors.Is(err, context.DeadlineExceeded):
		status = http.StatusGatewayTimeout
		code = "request_timeout"
		message = "request timed out"

	case errors.Is(err, apperr.ErrUnavailable):
		status = http.StatusServiceUnavailable
		code = "service_unavailable"
		message = "service temporarily unavailable"
		retryable = true

	default:
		authError(w, r, err, "chat request failed")
		return
	}

	logger := ctxlog.FromContext(r.Context())
	if status >= 500 {
		logger.Error(
			"chat request failed", "error", err, "status", status,
		)
	} else {
		logger.Warn(
			"chat request failed", "error", err, "status", status,
		)
	}

	writeChatJSON(w, r, status, httpresp.ErrorResponse{
		RequestID: ctxlog.RequestID(r.Context()),
		Error: httpresp.ErrorBody{
			Code:      code,
			Message:   message,
			Retryable: retryable,
		},
	})
}

func writeChatJSON(
	w http.ResponseWriter,
	r *http.Request,
	status int,
	body any,
) {
	if err := httpresp.RespondJSON(w, status, body); err != nil {
		ctxlog.FromContext(r.Context()).Error(
			"write chat response", "error", err,
		)
	}
}
