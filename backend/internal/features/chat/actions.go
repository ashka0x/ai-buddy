package chat

import (
	"context"
	"encoding/json"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/actions"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
)

func agentAction(a actions.Action) agentclient.Action {
	var args, result map[string]any
	_ = json.Unmarshal(a.PublicArgs, &args)
	_ = json.Unmarshal(a.Result, &result)
	return agentclient.Action{ID: a.ID, Tool: "execute_action", Kind: a.Kind, Args: args, Status: string(a.Status), Result: result}
}

func (s *Service) ConfirmAction(ctx context.Context, user auth.User, id string) (agentclient.Response, error) {
	if s.actions == nil {
		return agentclient.Response{}, apperr.ErrUnavailable
	}
	a, err := s.actions.GetOwned(ctx, user, id)
	if err != nil {
		return agentclient.Response{}, err
	}
	return s.send(ctx, user, a.ConversationID, "", s.agent.Chat, a.ID)
}
