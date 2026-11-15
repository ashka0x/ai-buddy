package agentclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const acceptedFrame = "event: status\ndata: {\"version\":\"1\",\"request_id\":\"run-1\",\"stage\":\"accepted\"}\n\n"
const finalFrame = "event: final\ndata: {\"version\":\"1\",\"request_id\":\"run-1\",\"reply\":\"answer\",\"actions\":[],\"sources\":[],\"error\":null}\n\n"

func TestStreamFramesAndFinalResponse(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n", "\r"} {
		t.Run(fmt.Sprintf("newline-%q", newline), func(t *testing.T) {
			input := "\ufeff: ping\n\n" + acceptedFrame +
				"event: status\ndata: {\"version\":\"1\",\ndata: \"request_id\":\"run-1\",\"stage\":\"thinking\"}\n\n" + finalFrame
			input = strings.ReplaceAll(input, "\n", newline)
			var stages []string
			response, err := readAgentStream(strings.NewReader(input), "run-1", func(status StatusEvent) error {
				stages = append(stages, status.Stage)
				return nil
			})
			if err != nil || response.Reply != "answer" || strings.Join(stages, ",") != "accepted,thinking" {
				t.Fatalf("invalid stream output/stages: %v", err)
			}
		})
	}
}

func TestStreamControlledFailureRemainsFinalResponse(t *testing.T) {
	stream := acceptedFrame + strings.Replace(finalFrame, `"error":null`, `"error":{"code":"llm_timeout","message":"Try later","retryable":true}`, 1)
	response, err := readAgentStream(strings.NewReader(stream), "run-1", nil)
	if err != nil || response.Reply != "answer" || response.Error == nil || response.Error.Code != "llm_timeout" || !response.Error.Retryable {
		t.Fatalf("controlled failure was not preserved in final: response=%+v error=%v", response, err)
	}
}

func TestStreamRejectsWrongContentTypeAndClosesBody(t *testing.T) {
	c, err := New("http://agent:8000", "service-secret", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	body := &streamBody{Reader: strings.NewReader("private upstream response")}
	c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: body}, nil
	})
	_, err = c.Stream(context.Background(), validRequest(), nil)
	if err == nil || !body.closed || strings.Contains(err.Error(), "private upstream response") {
		t.Fatalf("invalid content type was not safely rejected or body leaked: %v", err)
	}
}

func TestStreamRejectsBrokenProtocol(t *testing.T) {
	for name, stream := range map[string]string{
		"empty": "", "no terminal": acceptedFrame,
		"unterminated final": acceptedFrame + strings.TrimSuffix(finalFrame, "\n\n"),
		"wrong ID":           acceptedFrame + strings.ReplaceAll(finalFrame, "run-1", "another-run"),
		"no accepted":        finalFrame,
		"duplicate accepted": acceptedFrame + acceptedFrame + finalFrame,
		"invalid stage":      strings.ReplaceAll(acceptedFrame, "accepted", "secret-stage") + finalFrame,
		"bad JSON":           acceptedFrame + "event: final\ndata: invalid\n\n",
		"null collections":   acceptedFrame + strings.ReplaceAll(finalFrame, `"sources":[]`, `"sources":null`),
		"unexpected action":  acceptedFrame + "event: action\ndata: {}\n\n",
		"too large frame":    acceptedFrame + "event: final\ndata: " + strings.Repeat("x", maxResponseBytes+1) + "\n\n",
		"too large stream":   ":" + strings.Repeat("x\n:", (8<<20)/3+1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := readAgentStream(strings.NewReader(stream), "run-1", nil); err == nil {
				t.Fatal("invalid stream was accepted")
			}
		})
	}
	failure := errors.New("consumer disconnected")
	if _, err := readAgentStream(strings.NewReader(acceptedFrame+finalFrame), "run-1", func(StatusEvent) error { return failure }); !errors.Is(err, failure) {
		t.Fatal("callback error was lost")
	}
	stream := acceptedFrame + "event: error\ndata: {\"request_id\":\"run-1\",\"error\":{\"code\":\"internal_error\",\"message\":\"private information\",\"retryable\":false}}\n\n"
	if _, err := readAgentStream(strings.NewReader(stream), "run-1", nil); err == nil || strings.Contains(err.Error(), "private information") {
		t.Fatal("agent error was ignored or disclosed")
	}
}

type streamBody struct {
	io.Reader
	closed bool
}

func (b *streamBody) Close() error { b.closed = true; return nil }

func TestStreamHTTPBoundaryAndClosure(t *testing.T) {
	c, err := New("http://agent:8000", "service-secret", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	body := &streamBody{Reader: strings.NewReader(acceptedFrame + finalFrame)}
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.Header.Get("Accept") != "text/event-stream" || r.Header.Get("Authorization") != "Bearer service-secret" || r.Header.Get("X-Request-ID") != "run-1" {
			t.Fatal("invalid stream request headers")
		}
		var input Request
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		if input.History == nil || input.User.Attributes == nil || input.ExecutionContext.RunToken != "demo-run-token" {
			t.Fatal("invalid stream execution context")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream; charset=utf-8"}}, Body: body}, nil
	})
	if _, err := c.Stream(context.Background(), validRequest(), nil); err != nil || !body.closed {
		t.Fatalf("stream failed or body was not closed: %v", err)
	}
	c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("private response"))}, nil
	})
	_, err = c.Stream(context.Background(), validRequest(), nil)
	var status *HTTPError
	if !errors.As(err, &status) || status.StatusCode != 503 || strings.Contains(err.Error(), "private") {
		t.Fatal("HTTP stream failure was unsafe")
	}
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) { return nil, r.Context().Err() })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Stream(ctx, validRequest(), nil); !errors.Is(err, context.Canceled) {
		t.Fatal("stream cancellation was lost")
	}
}
