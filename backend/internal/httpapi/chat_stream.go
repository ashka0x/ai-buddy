package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/ashka0x/ai-buddy/backend/internal/httpresp"
)

func (h *ChatHandler) SendStream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		authError(w, r, apperr.ErrUnauthorized, "authentication required")
		return
	}
	message, err := readChatMessage(w, r)
	if err != nil {
		httpresp.RespondError(r.Context(), w, err, "invalid message request")
		return
	}
	h.serveStream(w, r, user, message, 15*time.Second)
}

// serveStream выполняет обращение к агенту в отдельной горутине, но пишет в HTTP
// только из горутины обработчика. До первого события ошибки остаются обычными
// HTTP-ответами; после открытия потока передаются как SSE-события.
func (h *ChatHandler) serveStream(w http.ResponseWriter, r *http.Request, user auth.User, message string, heartbeat time.Duration) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	type outcome struct {
		response agentclient.Response
		err      error
	}
	statuses := make(chan agentclient.StatusEvent)
	done := make(chan outcome, 1)
	go func() {
		// HTTP Recover middleware работает в другой горутине.
		defer func() {
			if p := recover(); p != nil {
				ctxlog.FromContext(ctx).Error("stream worker panicked", "panic_type", fmt.Sprintf("%T", p))
				done <- outcome{err: errors.New("stream worker failed")}
			}
		}()
		response, err := h.service.SendStream(ctx, user, r.PathValue("id"), message, func(status agentclient.StatusEvent) error {
			select {
			case statuses <- status:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		done <- outcome{response: response, err: err}
	}()

	controller := http.NewResponseController(w)
	defer func() { _ = controller.SetWriteDeadline(time.Time{}) }()
	opened := false
	requestID := ctxlog.RequestID(r.Context())
	write := func(event string, body any) error {
		var frame []byte
		if event == "ping" {
			frame = []byte(": ping\n\n")
		} else {
			data, err := json.Marshal(body)
			if err != nil {
				return err
			}
			frame = fmt.Appendf(nil, "event: %s\ndata: %s\n\n", event, data)
		}
		if err := controller.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		if !opened {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("X-Accel-Buffering", "no")
			opened = true
		}
		if _, err := w.Write(frame); err != nil {
			return err
		}
		return controller.Flush()
	}
	timer := time.NewTimer(heartbeat)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case status := <-statuses:
			requestID = status.RequestID
			if err := write("status", status); err != nil {
				return
			}
			timer.Reset(heartbeat)
		case <-timer.C:
			if opened {
				if err := write("ping", nil); err != nil {
					return
				}
			}
			timer.Reset(heartbeat)
		case result := <-done:
			if ctx.Err() != nil {
				return
			}
			if result.err != nil {
				if !opened {
					chatError(w, r, result.err)
					return
				}
				ctxlog.FromContext(ctx).Error("chat stream failed", "error", result.err)
				_ = write("error", httpresp.ErrorResponse{
					RequestID: requestID,
					Error: httpresp.ErrorBody{
						Code: "stream_failed", Message: "response stream interrupted", Retryable: false,
					},
				})
				return
			}
			_ = write("final", struct {
				RequestID string                  `json:"request_id"`
				Reply     string                  `json:"reply"`
				Sources   []agentclient.Source    `json:"sources"`
				Error     *agentclient.AgentError `json:"error"`
				Actions   []agentclient.Action    `json:"actions"`
			}{result.response.RequestID, result.response.Reply, result.response.Sources, result.response.Error, result.response.Actions})
			return
		}
	}
}
