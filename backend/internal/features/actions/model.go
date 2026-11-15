// Package actions описывает черновик бизнес-действия и его подтверждение.
// Выполнение действия во внешней системе здесь не реализовано.
package actions

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/google/uuid"
)

const DraftTTL = 15 * time.Minute
const MaxArgsBytes = 64 << 10

type Status string

const (
	NeedsConfirmation Status = "needs_confirmation"
	Running           Status = "running"
	Done              Status = "done"
	Denied            Status = "denied"
	Failed            Status = "failed"
	Unknown           Status = "unknown"
)

var (
	ErrExpired = fmt.Errorf(
		"action expired: %w", apperr.ErrConflict,
	)
	ErrInvalidState = fmt.Errorf(
		"invalid action state: %w", apperr.ErrConflict,
	)
)

// Action хранит полные Args для выполнения и отдельно PublicArgs для показа
// пользователю. Всю структуру нельзя сериализовать во внешний ответ напрямую.
type Action struct {
	ID             string
	OwnerID        string
	ConversationID string
	Kind           string

	Args       json.RawMessage
	PublicArgs json.RawMessage
	Status     Status
	Result     json.RawMessage

	CreatedAt time.Time
	ExpiresAt time.Time

	ConfirmedAt        *time.Time
	ConfirmedRequestID *string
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
}

// NewDraft создаёт черновик после проверки сценария и прав вызывающим кодом.
// Здесь проверяется формат аргументов, но не их смысл для конкретного Kind.
func NewDraft(
	ownerID, conversationID, kind string,
	args, publicArgs json.RawMessage,
	now time.Time,
) (Action, error) {
	conversation, err := uuid.Parse(conversationID)
	if err != nil ||
		strings.TrimSpace(ownerID) == "" ||
		strings.TrimSpace(kind) == "" ||
		now.IsZero() ||
		!validObject(args) ||
		!validObject(publicArgs) {
		return Action{}, apperr.ErrInvalidArgument
	}

	createdAt := now.UTC().Truncate(time.Microsecond)

	return Action{
		ID:             uuid.NewString(),
		OwnerID:        ownerID,
		ConversationID: conversation.String(),
		Kind:           kind,
		Args:           append(json.RawMessage{}, args...),
		PublicArgs:     append(json.RawMessage{}, publicArgs...),
		Status:         NeedsConfirmation,
		CreatedAt:      createdAt,
		ExpiresAt:      createdAt.Add(DraftTTL),
	}, nil
}

func validObject(raw json.RawMessage) bool {
	var object map[string]json.RawMessage

	return len(raw) > 0 &&
		len(raw) <= MaxArgsBytes &&
		json.Unmarshal(raw, &object) == nil &&
		object != nil
}

// Confirm фиксирует первое подтверждение и возвращает true только для него.
// Не запускает действие и не меняет Status; повтор сохраняет исходные данные.
// Для конкурентных запросов репозиторий вызывает метод под блокировкой строки.
func (a *Action) Confirm(
	requestID string,
	now time.Time,
) (bool, error) {
	id, err := uuid.Parse(requestID)
	if err != nil || now.IsZero() {
		return false, apperr.ErrInvalidArgument
	}

	// Повтор не меняет исходный request_id и срок действия.
	if a.ConfirmedAt != nil {
		return false, nil
	}

	if a.Status != NeedsConfirmation {
		return false, ErrInvalidState
	}
	if !now.Before(a.ExpiresAt) {
		return false, ErrExpired
	}

	confirmedAt := now.UTC().Truncate(time.Microsecond)
	canonicalRequestID := id.String()

	a.ConfirmedAt = &confirmedAt
	a.ConfirmedRequestID = &canonicalRequestID

	return true, nil
}
