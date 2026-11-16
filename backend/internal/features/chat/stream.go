package chat

import (
	"context"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
)

func (s *Service) SendStream(
	ctx context.Context,
	user auth.User,
	conversationID, text string,
	onStatus func(agentclient.StatusEvent) error,
) (agentclient.Response, error) {
	return s.send(ctx, user, conversationID, text, func(ctx context.Context, input agentclient.Request) (agentclient.Response, error) {
		if onStatus == nil {
			return agentclient.Response{}, apperr.ErrInvalidArgument
		}
		// Этот callback вызывается после проверок, захвата диалога и выдачи токена.
		if err := onStatus(agentclient.StatusEvent{
			Version: "1", RequestID: input.RequestID, Stage: "accepted",
		}); err != nil {
			return agentclient.Response{}, err
		}
		return s.agent.Stream(ctx, input, func(status agentclient.StatusEvent) error {
			// accepted уже отправлен Go; повтор Python не нужен фронтенду.
			if status.Stage == "accepted" {
				return nil
			}
			return onStatus(status)
		})
	})
}
