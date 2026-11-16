// Package chat проверяет доступ к диалогам, вызывает Python-агента
// и сохраняет историю независимо от способа доставки ответа: JSON или SSE.
package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
	"github.com/ashka0x/ai-buddy/backend/internal/features/actions"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/google/uuid"
)

const MaxMessageRunes = 8000

var ErrConversationBusy = fmt.Errorf(
	"conversation busy: %w", apperr.ErrConflict,
)

type ConversationRepository interface {
	CreateConversation(ctx context.Context, id, ownerID string) (Conversation, error)

	FindConversation(ctx context.Context, id, ownerID string) (Conversation, error)

	RecentMessages(ctx context.Context, conversationID, ownerID string) ([]Message, error)

	SaveExchange(
		ctx context.Context,
		conversationID, ownerID string,
		userMessage string,
		reply AssistantReply,
	) error

	ListConversations(ctx context.Context, ownerID string) ([]Conversation, error)
}

type Agent interface {
	Chat(context.Context, agentclient.Request) (agentclient.Response, error)

	Stream(
		context.Context,
		agentclient.Request,
		func(agentclient.StatusEvent) error,
	) (agentclient.Response, error)
}

type RunTokens interface {
	Issue(context.Context, auth.RunScope) (string, error)
	Revoke(context.Context, string) error
}

// Service управляет полным обращением к агенту: история, run_token и сохранение ответа.
// Одновременно допускается одно обращение на диалог; блокировка действует
// только в пределах этого экземпляра сервиса, а не между процессами Go.
type Service struct {
	conversations ConversationRepository
	agent         Agent
	tokens        RunTokens
	actions       *actions.Service

	requestTimeout  time.Duration
	finalizeTimeout time.Duration

	mu     sync.Mutex
	active map[string]struct{}
}

func NewService(
	conversations ConversationRepository,
	agent Agent,
	tokens RunTokens,
	requestTimeout, finalizeTimeout time.Duration,
	actionServices ...*actions.Service,
) (*Service, error) {
	if requestTimeout <= 0 || finalizeTimeout <= 0 {
		return nil, fmt.Errorf(
			"chat timeouts must be positive: %w",
			apperr.ErrInvalidArgument,
		)
	}

	service := &Service{
		conversations:   conversations,
		agent:           agent,
		tokens:          tokens,
		requestTimeout:  requestTimeout,
		finalizeTimeout: finalizeTimeout,
		active:          make(map[string]struct{}),
	}
	if len(actionServices) > 0 {
		service.actions = actionServices[0]
	}
	return service, nil
}

func (s *Service) CreateConversation(ctx context.Context, user auth.User) (Conversation, error) {
	if strings.TrimSpace(user.ID) == "" {
		return Conversation{}, apperr.ErrUnauthorized
	}

	return s.conversations.CreateConversation(
		ctx, uuid.NewString(), user.ID,
	)
}

func (s *Service) Send(
	ctx context.Context,
	user auth.User,
	conversationID, text string,
) (agentclient.Response, error) {
	return s.send(
		ctx, user, conversationID, text,
		func(ctx context.Context, input agentclient.Request) (agentclient.Response, error) {
			return s.agent.Chat(ctx, input)
		},
	)
}

// send объединяет проверки и сохранение для JSON и SSE. Ответ возвращается
// только после записи пары сообщений; run_token отзывается при любом исходе.
func (s *Service) send(
	ctx context.Context,
	user auth.User,
	conversationID, text string,
	call func(context.Context, agentclient.Request) (agentclient.Response, error),
	confirmedIDs ...string,
) (agentclient.Response, error) {
	if strings.TrimSpace(user.ID) == "" {
		return agentclient.Response{}, apperr.ErrUnauthorized
	}

	confirmedID := ""
	if len(confirmedIDs) > 0 {
		confirmedID = confirmedIDs[0]
	}
	id, err := uuid.Parse(conversationID)
	if err != nil ||
		(confirmedID == "" && strings.TrimSpace(text) == "") ||
		!utf8.ValidString(text) ||
		utf8.RuneCountInString(text) > MaxMessageRunes {
		return agentclient.Response{}, apperr.ErrInvalidArgument
	}

	// Разные строковые представления одного UUID дают один ключ.
	conversationID = id.String()

	ctx, cancel := context.WithTimeout(ctx, s.requestTimeout)
	defer cancel()

	// Сначала проверяем доступ, затем состояние занятости.
	if _, err := s.conversations.FindConversation(
		ctx, conversationID, user.ID,
	); err != nil {
		return agentclient.Response{}, err
	}

	if !s.tryStart(conversationID) {
		return agentclient.Response{}, ErrConversationBusy
	}
	defer s.finish(conversationID)
	requestID := ctxlog.RequestID(ctx)
	if uuid.Validate(requestID) != nil {
		requestID = uuid.NewString()
	}
	if confirmedID != "" {
		if s.actions == nil {
			return agentclient.Response{}, apperr.ErrUnavailable
		}
		a, fresh, err := s.actions.Confirm(ctx, user, conversationID, confirmedID, requestID)
		if err != nil {
			return agentclient.Response{}, err
		}
		if !fresh {
			return agentclient.Response{Version: "1", RequestID: requestID, Reply: "Подтверждение уже принято. Текущее состояние заявки показано в карточке. (тестовые данные)", Actions: []agentclient.Action{agentAction(a)}, Sources: []agentclient.Source{}}, nil
		}
	}

	// Историю читаем после захвата диалога.
	history, err := s.conversations.RecentMessages(
		ctx, conversationID, user.ID,
	)
	if err != nil {
		return agentclient.Response{}, err
	}

	scope := auth.RunScope{
		UserID:         user.ID,
		ConversationID: conversationID,
		RequestID:      requestID,
		AllowedTools:   []string{"get_current_user"},
	}
	var confirmedActionID *string
	if s.actions != nil {
		scope.AllowedTools = []string{"get_current_user", "prepare_action", "get_action"}
		if confirmedID != "" {
			scope.AllowedTools = []string{"get_current_user", "get_action", "execute_action"}
			scope.ConfirmedActionID = confirmedID
			confirmedActionID = &confirmedID
		}
	}
	token, err := s.tokens.Issue(ctx, scope)
	if err != nil {
		return agentclient.Response{}, err
	}
	defer s.revokeToken(ctx, token)

	agentHistory := make([]agentclient.Message, 0, len(history))
	for _, message := range history {
		agentHistory = append(agentHistory, agentclient.Message{
			Role:    message.Role,
			Content: message.Content,
		})
	}

	response, err := call(ctx, agentclient.Request{
		Version:        "1",
		RequestID:      requestID,
		ConversationID: conversationID,
		User: agentclient.UserContext{
			ID:         user.ID,
			Role:       user.Role,
			TeamID:     user.TeamID,
			Attributes: map[string]string{},
		},
		History:           agentHistory,
		Message:           text,
		ConfirmedActionID: confirmedActionID,
		ExecutionContext: agentclient.ExecutionContext{
			RunToken: token,
		},
	})
	if err != nil {
		if ctx.Err() != nil {
			return agentclient.Response{}, ctx.Err()
		}

		return agentclient.Response{}, fmt.Errorf(
			"call agent: %w",
			errors.Join(apperr.ErrUnavailable, err),
		)
	}

	if len(response.Actions) != 0 && s.actions == nil {
		return agentclient.Response{}, fmt.Errorf(
			"agent returned unsupported actions: %w",
			apperr.ErrUnavailable,
		)
	}
	for i, card := range response.Actions {
		a, err := s.actions.Get(ctx, user, conversationID, card.ID)
		if err != nil {
			return agentclient.Response{}, fmt.Errorf("verify agent action: %w", apperr.ErrUnavailable)
		}
		response.Actions[i] = agentAction(a)
	}
	if confirmedID != "" {
		// Возвращаем сохранённый исход, даже если модель пропустила карточку.
		a, err := s.actions.Get(ctx, user, conversationID, confirmedID)
		if err != nil {
			return agentclient.Response{}, err
		}
		response.Actions = []agentclient.Action{agentAction(a)}
		if a.Status != actions.Done {
			response.Reply = "Подтверждение принято. Текущее состояние заявки: " + string(a.Status) + ". Проверьте карточку; заявка ещё не подтверждена как отправленная. (тестовые данные)"
		}
	}
	if response.Actions == nil {
		response.Actions = []agentclient.Action{}
	}

	// Полученный ответ сохраняем даже при отключении браузера.
	saveCtx, saveCancel := context.WithTimeout(
		context.WithoutCancel(ctx),
		s.finalizeTimeout,
	)
	defer saveCancel()

	storedText := text
	if confirmedID != "" {
		storedText = "Подтверждаю отправку заявки " + confirmedID
	}
	if err := s.conversations.SaveExchange(
		saveCtx,
		conversationID, user.ID,
		storedText, storedReply(response),
	); err != nil {
		return agentclient.Response{}, err
	}

	return response, nil
}

func (s *Service) History(
	ctx context.Context,
	user auth.User,
	conversationID string,
) ([]Message, error) {
	if strings.TrimSpace(user.ID) == "" {
		return nil, apperr.ErrUnauthorized
	}

	id, err := uuid.Parse(conversationID)
	if err != nil {
		return nil, apperr.ErrInvalidArgument
	}

	return s.conversations.RecentMessages(
		ctx, id.String(), user.ID,
	)
}

func (s *Service) ListConversations(
	ctx context.Context,
	user auth.User,
) ([]Conversation, error) {
	if strings.TrimSpace(user.ID) == "" {
		return nil, apperr.ErrUnauthorized
	}

	return s.conversations.ListConversations(ctx, user.ID)
}

func (s *Service) tryStart(conversationID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.active[conversationID]; exists {
		return false
	}

	s.active[conversationID] = struct{}{}
	return true
}

func (s *Service) finish(conversationID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.active, conversationID)
}

func (s *Service) revokeToken(
	ctx context.Context,
	token string,
) {
	cleanupCtx, cancel := context.WithTimeout(
		context.WithoutCancel(ctx),
		s.finalizeTimeout,
	)
	defer cancel()

	if err := s.tokens.Revoke(cleanupCtx, token); err != nil {
		ctxlog.FromContext(ctx).Error(
			"revoke run token failed",
			"error", err,
		)
	}
}
