package chat

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
)

func TestSendPersistsReplyMetadataBeforeReturning(t *testing.T) {
	for _, mode := range []string{"json", "stream"} {
		t.Run(mode, func(t *testing.T) {
			link := "https://example.test/docs"
			var saved AssistantReply
			repo := &testConversations{saveReply: func(_ context.Context, _, _, _ string, reply AssistantReply) error {
				saved = reply
				return nil
			}}
			answer := func(_ context.Context, input agentclient.Request) (agentclient.Response, error) {
				return agentclient.Response{
					Version: "1", RequestID: input.RequestID, Reply: "Try later",
					Actions: []agentclient.Action{},
					Sources: []agentclient.Source{{ID: "doc-1", Title: "Guide", URL: &link, Snippet: "Excerpt", IsTestData: true}},
					Error:   &agentclient.AgentError{Code: "llm_timeout", Message: "Try later", Retryable: true},
				}, nil
			}
			agent := streamingTestAgent{
				testAgent: answer,
				stream: func(ctx context.Context, input agentclient.Request, _ func(agentclient.StatusEvent) error) (agentclient.Response, error) {
					return answer(ctx, input)
				},
			}
			s, err := NewService(repo, agent, &testTokens{}, time.Second, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			var result agentclient.Response
			if mode == "stream" {
				result, err = s.SendStream(context.Background(), auth.User{ID: "u-1"}, testConversationID, "hello", func(agentclient.StatusEvent) error { return nil })
			} else {
				result, err = s.Send(context.Background(), auth.User{ID: "u-1"}, testConversationID, "hello")
			}
			if err != nil {
				t.Fatal(err)
			}
			if saved.RequestID != result.RequestID || saved.Content != result.Reply || len(saved.Sources) != 1 || saved.Error == nil {
				t.Fatalf("reply metadata not saved: %+v", saved)
			}
			if !reflect.DeepEqual(saved.Sources[0], Source{ID: "doc-1", Title: "Guide", URL: &link, Snippet: "Excerpt", IsTestData: true}) ||
				*saved.Error != (ReplyError{Code: "llm_timeout", Message: "Try later", Retryable: true}) {
				t.Fatalf("source or controlled failure changed: %+v", saved)
			}
		})
	}
}
