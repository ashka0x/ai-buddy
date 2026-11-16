package actions

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/google/uuid"
)

var ErrConfirmationRequired = errors.New("confirmation required")

// LeaveCreator отправляет заявку в синтетический корпоративный сервис.
// ID действия служит ключом идемпотентности; неизвестный исход не повторяем автоматически.
type LeaveCreator interface {
	Submit(context.Context, string, string, string) (json.RawMessage, error)
}

type Repository interface {
	Create(context.Context, Action) error

	Find(
		ctx context.Context,
		id, ownerID, conversationID string,
	) (Action, error)

	Confirm(
		ctx context.Context,
		id, ownerID, conversationID, requestID string,
		now time.Time,
	) (Action, bool, error)
	FindOwned(ctx context.Context, id, ownerID string) (Action, error)
	List(ctx context.Context, ownerID, conversationID string) ([]Action, error)
	Claim(ctx context.Context, id, ownerID, conversationID, requestID string, now time.Time) (Action, bool, error)
	Finish(ctx context.Context, id, ownerID, conversationID string, status Status, result json.RawMessage) (Action, error)
}

type Service struct {
	repo            Repository
	leave           LeaveCreator
	now             func() time.Time
	finalizeTimeout time.Duration
}

func NewService(repo Repository, leave LeaveCreator, finalizeTimeout time.Duration) *Service {
	return &Service{repo: repo, leave: leave, now: time.Now, finalizeTimeout: finalizeTimeout}
}

func allowed(user auth.User) error {
	if user.ID == "" {
		return apperr.ErrUnauthorized
	}
	if user.Role != "intern" && user.Role != "mentor" && user.Role != "admin" {
		return apperr.ErrForbidden
	}
	return nil
}

func validIDs(ids ...string) bool {
	for _, id := range ids {
		if uuid.Validate(id) != nil {
			return false
		}
	}
	return true
}

func (s *Service) Prepare(ctx context.Context, user auth.User, conversationID, kind string, raw json.RawMessage) (Action, error) {
	if err := allowed(user); err != nil {
		return Action{}, err
	}
	if kind != CreateLeaveKind {
		return Action{}, apperr.ErrInvalidArgument
	}
	args, err := ParseLeaveArgs(raw, s.now())
	if err != nil {
		return Action{}, err
	}
	normalized, err := json.Marshal(args)
	if err != nil {
		return Action{}, err
	}
	a, err := NewDraft(user.ID, conversationID, kind, normalized, normalized, s.now())
	if err != nil {
		return Action{}, err
	}
	if err := s.repo.Create(ctx, a); err != nil {
		return Action{}, err
	}
	return a, nil
}

func (s *Service) Get(ctx context.Context, user auth.User, conversationID, id string) (Action, error) {
	if err := allowed(user); err != nil {
		return Action{}, err
	}
	if !validIDs(conversationID, id) {
		return Action{}, apperr.ErrInvalidArgument
	}
	return s.repo.Find(ctx, id, user.ID, conversationID)
}

func (s *Service) GetOwned(ctx context.Context, user auth.User, id string) (Action, error) {
	if err := allowed(user); err != nil {
		return Action{}, err
	}
	if !validIDs(id) {
		return Action{}, apperr.ErrInvalidArgument
	}
	return s.repo.FindOwned(ctx, id, user.ID)
}

func (s *Service) List(ctx context.Context, user auth.User, conversationID string) ([]Action, error) {
	if err := allowed(user); err != nil {
		return nil, err
	}
	if !validIDs(conversationID) {
		return nil, apperr.ErrInvalidArgument
	}
	return s.repo.List(ctx, user.ID, conversationID)
}

func (s *Service) Confirm(ctx context.Context, user auth.User, conversationID, id, requestID string) (Action, bool, error) {
	if err := allowed(user); err != nil {
		return Action{}, false, err
	}
	if !validIDs(conversationID, id, requestID) {
		return Action{}, false, apperr.ErrInvalidArgument
	}
	a, err := s.repo.Find(ctx, id, user.ID, conversationID)
	if err != nil {
		return Action{}, false, err
	}
	// Между подготовкой и подтверждением может наступить следующий день.
	if a.ConfirmedAt == nil {
		if _, err := ParseLeaveArgs(a.Args, s.now()); err != nil {
			return Action{}, false, err
		}
	}
	return s.repo.Confirm(ctx, id, user.ID, conversationID, requestID, s.now())
}

func (s *Service) Execute(ctx context.Context, user auth.User, scope auth.RunScope, id string) (Action, error) {
	if err := allowed(user); err != nil {
		return Action{}, err
	}
	if !validIDs(id, scope.ConversationID, scope.RequestID) {
		return Action{}, apperr.ErrInvalidArgument
	}
	if scope.UserID != user.ID || scope.ConfirmedActionID != id {
		return Action{}, apperr.ErrForbidden
	}
	a, fresh, err := s.repo.Claim(ctx, id, user.ID, scope.ConversationID, scope.RequestID, s.now())
	if err != nil || !fresh {
		return a, err
	}
	status := Done
	args, parseErr := ParseLeaveArgs(a.Args, s.now())
	var result json.RawMessage
	if parseErr != nil || a.Kind != CreateLeaveKind {
		status = Failed
		result = json.RawMessage(`{"code":"invalid_arguments","is_test_data":true}`)
	} else {
		result, err = s.leave.Submit(ctx, a.ID, user.ID, args.Date)
		if err != nil {
			status = Unknown
			result = json.RawMessage(`{"code":"outcome_unknown","is_test_data":true}`)
			if errors.Is(err, apperr.ErrForbidden) {
				status = Denied
				result = json.RawMessage(`{"code":"permission_denied","is_test_data":true}`)
			} else if errors.Is(err, apperr.ErrInvalidArgument) {
				status = Failed
				result = json.RawMessage(`{"code":"invalid_arguments","is_test_data":true}`)
			}
		}
	}
	// Отмена обращения или отключение браузера не отменяет уже выполненную операцию.
	finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.finalizeTimeout)
	defer cancel()
	return s.repo.Finish(finalCtx, a.ID, user.ID, a.ConversationID, status, result)
}
