package agentclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"
)

type StatusEvent struct {
	Version   string `json:"version"`
	RequestID string `json:"request_id"`
	Stage     string `json:"stage"`
}

var ErrIncompleteStream = errors.New("agent stream ended without a terminal event")

// Stream передаёт только проверенные статусы. final возвращается вызывающему коду,
// который должен сохранить ответ до отправки его пользователю.
func (c *Client) Stream(
	ctx context.Context,
	input Request,
	onStatus func(StatusEvent) error,
) (Response, error) {
	if input.Version != "1" || input.RequestID == "" || input.ConversationID == "" ||
		input.User.ID == "" || input.ExecutionContext.RunToken == "" {
		return Response{}, errors.New("agent request is missing required context")
	}
	if input.History == nil {
		input.History = []Message{}
	}
	if input.User.Attributes == nil {
		input.User.Attributes = map[string]string{}
	}
	body, err := json.Marshal(input)
	if err != nil {
		return Response{}, fmt.Errorf("encode agent request: %w", err)
	}
	if len(body) > 1<<20 {
		return Response{}, errors.New("agent request exceeds 1 MiB")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return Response{}, fmt.Errorf("create agent request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "text/event-stream")
	request.Header.Set("Authorization", "Bearer "+c.token)
	request.Header.Set("X-Request-ID", input.RequestID)
	response, err := c.http.Do(request)
	if err != nil {
		return Response{}, fmt.Errorf("call agent stream: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Response{}, &HTTPError{StatusCode: response.StatusCode}
	}
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || mediaType != "text/event-stream" {
		return Response{}, errors.New("agent returned an unexpected content type")
	}
	return readAgentStream(response.Body, input.RequestID, onStatus)
}

func readAgentStream(reader io.Reader, requestID string, onStatus func(StatusEvent) error) (Response, error) {
	// Ограничены и отдельный кадр, и весь входящий поток.
	limited := &io.LimitedReader{R: reader, N: 8<<20 + 1}
	scanner := bufio.NewScanner(limited)
	scanner.Split(scanSSELines)
	scanner.Buffer(make([]byte, 4096), maxResponseBytes+64)
	var event string
	var data strings.Builder
	firstLine, accepted := true, false
	events := 0
	for scanner.Scan() {
		line := scanner.Text()
		if firstLine {
			line = strings.TrimPrefix(line, "\ufeff")
			firstLine = false
		}
		if !utf8.ValidString(line) || limited.N <= 0 {
			return Response{}, errors.New("agent stream encoding or size is invalid")
		}
		if line == "" {
			if data.Len() == 0 {
				event = ""
				continue
			}
			events++
			if events > 256 {
				return Response{}, errors.New("agent sent too many stream events")
			}
			payload := strings.TrimSuffix(data.String(), "\n")
			switch event {
			case "status":
				var status StatusEvent
				if json.Unmarshal([]byte(payload), &status) != nil || status.Version != "1" || status.RequestID != requestID {
					return Response{}, errors.New("invalid agent status event")
				}
				switch status.Stage {
				case "accepted":
					if accepted {
						return Response{}, errors.New("duplicate accepted status")
					}
					accepted = true
				case "retrieving", "thinking", "calling_tool":
					if !accepted {
						return Response{}, errors.New("agent stream must start with accepted")
					}
				default:
					return Response{}, errors.New("invalid agent stage")
				}
				if onStatus != nil {
					if err := onStatus(status); err != nil {
						return Response{}, err
					}
				}
			case "action":
				// Промежуточные карточки агента ещё не проверены. Передаём карточки
				// после сверки итогового ответа с записями Go в БД.
				var action struct {
					Version   string  `json:"version"`
					RequestID string  `json:"request_id"`
					Action    *Action `json:"action"`
				}
				if !accepted || json.Unmarshal([]byte(payload), &action) != nil || action.Version != "1" || action.RequestID != requestID || action.Action == nil || action.Action.ID == "" {
					return Response{}, errors.New("invalid agent action event")
				}
			case "final":
				var final Response
				if !accepted || json.Unmarshal([]byte(payload), &final) != nil || final.Version != "1" || final.RequestID != requestID ||
					strings.TrimSpace(final.Reply) == "" || final.Actions == nil || final.Sources == nil {
					return Response{}, errors.New("invalid agent final event")
				}
				return final, nil
			case "error":
				var failure struct {
					RequestID string      `json:"request_id"`
					Error     *AgentError `json:"error"`
				}
				if !accepted || json.Unmarshal([]byte(payload), &failure) != nil || failure.RequestID != requestID || failure.Error == nil ||
					failure.Error.Code == "" || failure.Error.Message == "" {
					return Response{}, errors.New("invalid agent error event")
				}
				// Сырой текст аварии Python не передаём ни в ответ, ни в логи Go.
				return Response{}, errors.New("agent reported a stream failure")
			default:
				// Неизвестные события не пропускаем через транспортный контракт.
				return Response{}, errors.New("unsupported agent stream event")
			}
			event = ""
			data.Reset()
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event = value
		case "data":
			if data.Len()+len(value)+1 > maxResponseBytes {
				return Response{}, errors.New("agent event exceeds 2 MiB")
			}
			data.WriteString(value)
			data.WriteByte('\n')
		}
	}
	if err := scanner.Err(); err != nil {
		return Response{}, fmt.Errorf("read agent stream: %w", err)
	}
	return Response{}, ErrIncompleteStream
}

// SSE допускает LF, CRLF и CR. Незавершённый при EOF кадр не отправляется.
func scanSSELines(data []byte, atEOF bool) (int, []byte, error) {
	for i, b := range data {
		if b == '\n' {
			return i + 1, data[:i], nil
		}
		if b == '\r' {
			if i+1 == len(data) && !atEOF {
				return 0, nil, nil
			}
			advance := i + 1
			if advance < len(data) && data[advance] == '\n' {
				advance++
			}
			return advance, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}
