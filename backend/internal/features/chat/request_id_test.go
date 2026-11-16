package chat

import (
	"context"
	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/google/uuid"
	"testing"
)

func TestSendUsesHTTPContextRequestID(t *testing.T) {
	id := uuid.NewString()
	ctx := ctxlog.WithRequestID(context.Background(), id)
	tokens := &testTokens{issue: func(_ context.Context, scope auth.RunScope) (string, error) {
		if scope.RequestID != id {
			t.Error("token correlation ID differs from HTTP")
		}
		return "test-run-secret", nil
	}}
	agent := testAgent(func(ctx context.Context, req agentclient.Request) (agentclient.Response, error) {
		if req.RequestID != id {
			t.Error("Python correlation ID differs from HTTP")
		}
		return successfulAgent(ctx, req)
	})
	s := newTestService(t, &testConversations{}, agent, tokens)
	response, err := s.Send(ctx, auth.User{ID: "u-1"}, testConversationID, "hello")
	if err != nil || response.RequestID != id {
		t.Fatalf("correlation ID lost: %v", err)
	}
}
