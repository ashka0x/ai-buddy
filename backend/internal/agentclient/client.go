// Package agentclient реализует HTTP-контракт Go → Python для JSON и SSE.
// Клиент проверяет формат ответа; доступ к данным и действиям проверяют Go-сервисы.
package agentclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxResponseBytes = 2 << 20

type Client struct {
	endpoint string
	token    string
	http     *http.Client
}

func New(baseURL, serviceToken string, timeout time.Duration) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("AGENT_BASE_URL must be an HTTP(S) URL without credentials, query or fragment")
	}
	if strings.TrimSpace(serviceToken) == "" {
		return nil, errors.New("AGENT_SERVICE_TOKEN must not be empty")
	}
	if timeout <= 0 {
		return nil, errors.New("agent HTTP timeout must be positive")
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/chat"
	u.RawPath = ""
	return &Client{
		endpoint: u.String(),
		token:    serviceToken,
		http: &http.Client{
			Timeout: timeout,
			// Не пересылаем секрет при редиректе на другой адрес.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// HTTPError означает отсутствие штатного ответа ChatResponse.
// Сырые ответы Python/прокси сюда не включаются: они могут содержать секреты.
type HTTPError struct {
	StatusCode int
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("agent returned HTTP %d", e.StatusCode)
}

func (c *Client) Chat(ctx context.Context, input Request) (Response, error) {
	if input.Version != "1" || input.RequestID == "" || input.ConversationID == "" ||
		input.User.ID == "" || input.ExecutionContext.RunToken == "" {
		return Response{}, errors.New("agent request is missing required context or has unsupported version")
	}
	// Пустые коллекции в контракте — [] и {}, а не null.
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
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return Response{}, fmt.Errorf("create agent HTTP request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+c.token)
	request.Header.Set("X-Request-ID", input.RequestID)
	response, err := c.http.Do(request)
	if err != nil {
		return Response{}, fmt.Errorf("call agent: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Response{}, &HTTPError{StatusCode: response.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return Response{}, fmt.Errorf("read agent response: %w", err)
	}
	if len(data) > maxResponseBytes {
		return Response{}, errors.New("agent response exceeds 2 MiB")
	}
	var output Response
	if err := json.Unmarshal(data, &output); err != nil {
		return Response{}, fmt.Errorf("decode agent response: %w", err)
	}
	if output.Version != "1" || output.RequestID != input.RequestID ||
		strings.TrimSpace(output.Reply) == "" || output.Actions == nil || output.Sources == nil {
		return Response{}, errors.New("agent response violates the basic response contract")
	}
	// Контролируемая ошибка при HTTP 200 — часть ответа, а не сетевая ошибка.
	// Проверки конкретных действий и прав выполняет Go-сервис, не HTTP-клиент.
	return output, nil
}
