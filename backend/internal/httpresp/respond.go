package httpresp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
)

// ErrorResponse описывает содержимое сообщения об ошибке API.
// swagger:model ErrorResponse
type ErrorResponse struct {
	// Error содержит публичное описание ошибки.
	Error     ErrorBody `json:"error"`
	RequestID string    `json:"request_id"`
}

// ErrorBody содержит только безопасные сведения для пользователя.
type ErrorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

// RespondJSON кодирует JSON до отправки заголовков и возвращает ошибки записи.
// Если запись уже началась, вызывающий код не должен отправлять второй ответ.
func RespondJSON(w http.ResponseWriter, status int, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode JSON response: %w", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("write JSON response: %w", err)
	}
	return nil
}

func RespondError(ctx context.Context, w http.ResponseWriter, err error, publicMsg string) {
	status := statusFromError(err)

	logger := ctxlog.FromContext(ctx)
	if status >= 500 {
		logger.Error(publicMsg, "error", err, "status", status)
	} else {
		logger.Warn(publicMsg, "error", err, "status", status)
	}

	// Внутренняя причина остаётся в логах, даже если вызывающий код ошибочно
	// передал её вместо публичного сообщения.
	if status >= 500 {
		publicMsg = "internal server error"
	} else if publicMsg == "" {
		publicMsg = http.StatusText(status)
	}
	body := ErrorResponse{
		RequestID: ctxlog.RequestID(ctx),
		Error: ErrorBody{
			Code: codeFromStatus(status), Message: publicMsg, Retryable: false,
		},
	}
	if writeErr := RespondJSON(w, status, body); writeErr != nil {
		logger.Error("write error response", "error", writeErr)
	}
}

func statusFromError(err error) int {
	switch {
	case errors.Is(err, apperr.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, apperr.ErrInvalidArgument):
		return http.StatusBadRequest
	case errors.Is(err, apperr.ErrConflict):
		return http.StatusConflict
	case errors.Is(err, apperr.ErrUnauthorized):
		return http.StatusUnauthorized
	case errors.Is(err, apperr.ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, apperr.ErrMethodNotAllowed):
		return http.StatusMethodNotAllowed
	case errors.Is(err, apperr.ErrUnavailable):
		return http.StatusServiceUnavailable
	case errors.Is(err, apperr.ErrPayloadTooLarge):
		return http.StatusRequestEntityTooLarge
	default:
		return http.StatusInternalServerError
	}
}

func codeFromStatus(status int) string {
	switch status {
	case http.StatusNotFound:
		return "not_found"
	case http.StatusBadRequest:
		return "invalid_argument"
	case http.StatusConflict:
		return "conflict"
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusForbidden:
		return "permission_denied"
	case http.StatusMethodNotAllowed:
		return "method_not_allowed"
	case http.StatusServiceUnavailable:
		return "service_unavailable"
	case http.StatusRequestEntityTooLarge:
		return "payload_too_large"
	default:
		return "internal_error"
	}
}
