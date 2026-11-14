package agentclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func validRequest() Request {
	return Request{
		Version: "1", RequestID: "run-1", ConversationID: "conversation-1",
		User: UserContext{ID: "user-1", Role: "intern"}, Message: "Привет",
		ExecutionContext: ExecutionContext{RunToken: "demo-run-token"},
	}
}

func TestChatProtocolAndHandledFailure(t *testing.T) {
	c, err := New("http://agent:8000", "demo-service-token", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.URL.Path != "/chat" ||
			r.Header.Get("Authorization") != "Bearer demo-service-token" ||
			r.Header.Get("Accept") != "application/json" {
			t.Fatalf("wrong outgoing request: %s %s", r.Method, r.URL.Path)
		}
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request["history"] == nil || request["user"].(map[string]any)["attributes"] == nil {
			t.Fatal("empty collections must not be null")
		}
		if request["execution_context"].(map[string]any)["run_token"] != "demo-run-token" {
			t.Fatal("MCP token did not reach execution_context")
		}
		body := `{"version":"1","request_id":"run-1","reply":"Попробуй позже","actions":[],"sources":[],"error":{"code":"llm_timeout","message":"Timeout","retryable":true}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	output, err := c.Chat(context.Background(), validRequest())
	if err != nil || output.Error == nil || output.Error.Code != "llm_timeout" {
		t.Fatalf("controlled failure lost: output=%+v err=%v", output, err)
	}
}

func TestChatRejectsInvalidResponses(t *testing.T) {
	for _, body := range []string{
		`<html>proxy error</html>`,
		`{"version":"1","request_id":"someone-else","reply":"OK","actions":[],"sources":[],"error":null}`,
		`{"version":"1","request_id":"run-1","reply":"OK","actions":null,"sources":[],"error":null}`,
	} {
		c, _ := New("http://agent:8000", "demo", time.Second)
		c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		if _, err := c.Chat(context.Background(), validRequest()); err == nil {
			t.Fatalf("accepted invalid response: %s", body)
		}
	}
}

func TestChatHTTPErrorDoesNotExposeBody(t *testing.T) {
	c, _ := New("http://agent:8000", "demo", time.Second)
	c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("sensitive body"))}, nil
	})
	_, err := c.Chat(context.Background(), validRequest())
	var httpError *HTTPError
	if !errors.As(err, &httpError) || httpError.StatusCode != 503 || strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("unsafe or untyped HTTP error: %v", err)
	}
}

func TestChatPropagatesCancellation(t *testing.T) {
	c, _ := New("http://agent:8000", "demo", time.Second)
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, r.Context().Err()
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Chat(ctx, validRequest()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
}
