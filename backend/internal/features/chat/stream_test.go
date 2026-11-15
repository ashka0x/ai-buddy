package chat

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
)

type streamingTestAgent struct {
	testAgent
	stream func(context.Context, agentclient.Request, func(agentclient.StatusEvent) error) (agentclient.Response, error)
}

func TestSendStreamFailureDoesNotSavePartialReply(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure error
		cancel  bool
	}{
		{name: "missing final", failure: agentclient.ErrIncompleteStream},
		{name: "client canceled", failure: context.Canceled, cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			saved, revoked := false, false
			repo := &testConversations{save: func(context.Context, string, string, string, string) error {
				saved = true
				return nil
			}}
			tokens := &testTokens{revoke: func(ctx context.Context, _ string) error {
				assertFinalizationContext(t, ctx)
				revoked = true
				return nil
			}}
			agent := streamingTestAgent{stream: func(_ context.Context, input agentclient.Request, emit func(agentclient.StatusEvent) error) (agentclient.Response, error) {
				if err := emit(agentclient.StatusEvent{Version: "1", RequestID: input.RequestID, Stage: "thinking"}); err != nil {
					return agentclient.Response{}, err
				}
				if tc.cancel {
					cancel()
				}
				return agentclient.Response{}, tc.failure
			}}
			s, err := NewService(repo, agent, tokens, time.Second, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.SendStream(ctx, auth.User{ID: "u-1"}, testConversationID, "hello", func(agentclient.StatusEvent) error { return nil })
			if !errors.Is(err, tc.failure) || (!tc.cancel && !errors.Is(err, apperr.ErrUnavailable)) {
				t.Fatalf("wrong stream failure: %v", err)
			}
			if saved || !revoked || !s.tryStart(testConversationID) {
				t.Fatal("partial reply saved or token/conversation leaked")
			}
			s.finish(testConversationID)
		})
	}
}

func TestSendStreamSaveFailureDoesNotReturnSuccessfulFinal(t *testing.T) {
	failure := errors.New("save failed")
	revoked := false
	repo := &testConversations{save: func(context.Context, string, string, string, string) error { return failure }}
	tokens := &testTokens{revoke: func(context.Context, string) error { revoked = true; return nil }}
	agent := streamingTestAgent{stream: func(ctx context.Context, input agentclient.Request, _ func(agentclient.StatusEvent) error) (agentclient.Response, error) {
		return successfulAgent(ctx, input)
	}}
	s, err := NewService(repo, agent, tokens, time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	response, err := s.SendStream(context.Background(), auth.User{ID: "u-1"}, testConversationID, "hello", func(agentclient.StatusEvent) error { return nil })
	if !errors.Is(err, failure) || response.Reply != "" || !revoked {
		t.Fatalf("unsaved final escaped: response=%+v error=%v revoked=%v", response, err, revoked)
	}
}

func (a streamingTestAgent) Stream(ctx context.Context, input agentclient.Request, emit func(agentclient.StatusEvent) error) (agentclient.Response, error) {
	return a.stream(ctx, input, emit)
}

func TestSendStreamSavesBeforeReturningAndFiltersAccepted(t *testing.T) {
	var events []string
	repo := &testConversations{save: func(context.Context, string, string, string, string) error {
		events = append(events, "save")
		return nil
	}}
	tokens := &testTokens{revoke: func(context.Context, string) error { events = append(events, "revoke"); return nil }}
	agent := streamingTestAgent{testAgent: func(context.Context, agentclient.Request) (agentclient.Response, error) {
		t.Fatal("stream fell back to JSON")
		return agentclient.Response{}, nil
	}, stream: func(ctx context.Context, input agentclient.Request, emit func(agentclient.StatusEvent) error) (agentclient.Response, error) {
		for _, stage := range []string{"accepted", "thinking"} {
			if err := emit(agentclient.StatusEvent{Version: "1", RequestID: input.RequestID, Stage: stage}); err != nil {
				return agentclient.Response{}, err
			}
		}
		return successfulAgent(ctx, input)
	}}
	s, err := NewService(repo, agent, tokens, 1e9, 1e9)
	if err != nil {
		t.Fatal(err)
	}
	response, err := s.SendStream(context.Background(), auth.User{ID: "u-1"}, testConversationID, "hello", func(status agentclient.StatusEvent) error {
		events = append(events, status.Stage)
		return nil
	})
	if err != nil || response.Reply != "answer" || !reflect.DeepEqual(events, []string{"accepted", "thinking", "save", "revoke"}) {
		t.Fatalf("incorrect stream lifecycle: %v, %v", events, err)
	}
}

func TestSendStreamConsumerFailureRevokesAndReleases(t *testing.T) {
	revoked := false
	tokens := &testTokens{revoke: func(context.Context, string) error { revoked = true; return nil }}
	agent := streamingTestAgent{stream: func(context.Context, agentclient.Request, func(agentclient.StatusEvent) error) (agentclient.Response, error) {
		t.Fatal("agent started after the first write failed")
		return agentclient.Response{}, nil
	}}
	s, err := NewService(&testConversations{}, agent, tokens, 1e9, 1e9)
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("browser disconnected")
	_, err = s.SendStream(context.Background(), auth.User{ID: "u-1"}, testConversationID, "hello", func(agentclient.StatusEvent) error { return failure })
	if !errors.Is(err, failure) || !revoked || !s.tryStart(testConversationID) {
		t.Fatal("failed stream leaked its token or busy state")
	}
	s.finish(testConversationID)
}
