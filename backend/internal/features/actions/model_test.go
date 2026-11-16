package actions

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/google/uuid"
)

func draftFixture(t *testing.T) Action {
	t.Helper()
	a, err := NewDraft("u-1", "123e4567-e89b-42d3-a456-426614174000", "test_operation", json.RawMessage(`{"internal":"value"}`), json.RawMessage(`{"description":"test"}`), time.Date(2026, 11, 15, 20, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestNewDraftOwnsArgumentsAndHasFixedExpiry(t *testing.T) {
	private := json.RawMessage(`{"secret":"x"}`)
	public := json.RawMessage(`{"safe":"y"}`)
	now := time.Date(2026, 11, 15, 20, 0, 0, 123456789, time.FixedZone("MSK", 3*3600))
	a, err := NewDraft("u-1", "123E4567-E89B-42D3-A456-426614174000", "test_operation", private, public, now)
	if err != nil {
		t.Fatal(err)
	}
	if uuid.Validate(a.ID) != nil || a.ConversationID != "123e4567-e89b-42d3-a456-426614174000" || a.OwnerID != "u-1" || a.Kind != "test_operation" || a.Status != NeedsConfirmation {
		t.Fatalf("invalid draft identity/status: %+v", a)
	}
	if a.CreatedAt.Location() != time.UTC || !a.CreatedAt.Equal(now.Truncate(time.Microsecond)) || a.ExpiresAt.Sub(a.CreatedAt) != 15*time.Minute || a.ConfirmedAt != nil || a.ConfirmedRequestID != nil || a.Result != nil {
		t.Fatalf("invalid initial lifecycle: %+v", a)
	}
	private[2], public[2] = 'X', 'Y'
	if string(a.Args) != `{"secret":"x"}` || string(a.PublicArgs) != `{"safe":"y"}` {
		t.Fatal("caller can mutate stored draft arguments")
	}
}

func TestNewDraftRejectsInvalidContextAndArguments(t *testing.T) {
	for _, tc := range []struct {
		name, owner, conversation, kind string
		args, public                    json.RawMessage
		now                             time.Time
	}{
		{"no owner", " ", "123e4567-e89b-42d3-a456-426614174000", "test_operation", []byte(`{}`), []byte(`{}`), time.Now()},
		{"bad conversation", "u-1", "invalid", "test_operation", []byte(`{}`), []byte(`{}`), time.Now()},
		{"no kind", "u-1", "123e4567-e89b-42d3-a456-426614174000", " ", []byte(`{}`), []byte(`{}`), time.Now()},
		{"null args", "u-1", "123e4567-e89b-42d3-a456-426614174000", "test_operation", []byte(`null`), []byte(`{}`), time.Now()},
		{"array args", "u-1", "123e4567-e89b-42d3-a456-426614174000", "test_operation", []byte(`[]`), []byte(`{}`), time.Now()},
		{"private malformed", "u-1", "123e4567-e89b-42d3-a456-426614174000", "test_operation", []byte(`{`), []byte(`{}`), time.Now()},
		{"public null", "u-1", "123e4567-e89b-42d3-a456-426614174000", "test_operation", []byte(`{}`), []byte(`null`), time.Now()},
		{"oversize args", "u-1", "123e4567-e89b-42d3-a456-426614174000", "test_operation", []byte(`{"data":"` + strings.Repeat("x", 64<<10) + `"}`), []byte(`{}`), time.Now()},
		{"no clock", "u-1", "123e4567-e89b-42d3-a456-426614174000", "test_operation", []byte(`{}`), []byte(`{}`), time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewDraft(tc.owner, tc.conversation, tc.kind, tc.args, tc.public, tc.now); !errors.Is(err, apperr.ErrInvalidArgument) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestConfirmIsIdempotentAndPreservesArgumentsAndExpiry(t *testing.T) {
	a := draftFixture(t)
	before := a
	requestID := uuid.NewString()
	confirmedAt := a.CreatedAt.Add(time.Minute)
	fresh, err := a.Confirm(requestID, confirmedAt)
	if err != nil || !fresh || a.ConfirmedAt == nil || !a.ConfirmedAt.Equal(confirmedAt) || a.ConfirmedRequestID == nil || *a.ConfirmedRequestID != requestID {
		t.Fatalf("first confirm: fresh=%v err=%v action=%+v", fresh, err, a)
	}
	if a.Status != NeedsConfirmation || !a.ExpiresAt.Equal(before.ExpiresAt) || !reflect.DeepEqual(a.Args, before.Args) || !reflect.DeepEqual(a.PublicArgs, before.PublicArgs) {
		t.Fatal("confirmation started execution or changed immutable fields")
	}
	confirmed := a
	// Повтор возвращает прежнюю фиксацию даже после истечения срока.
	fresh, err = a.Confirm(uuid.NewString(), a.ExpiresAt.Add(time.Hour))
	if err != nil || fresh || !reflect.DeepEqual(a, confirmed) {
		t.Fatal("repeat confirmation changed the request or renewed expiry")
	}
}

func TestConfirmRejectsExpiredInvalidAndTerminalDraftsWithoutMutation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    Status
		requestID string
		atExpiry  bool
		want      error
	}{
		{"expired boundary", NeedsConfirmation, uuid.NewString(), true, ErrExpired},
		{"running", Running, uuid.NewString(), false, ErrInvalidState},
		{"done", Done, uuid.NewString(), false, ErrInvalidState},
		{"denied", Denied, uuid.NewString(), false, ErrInvalidState},
		{"failed", Failed, uuid.NewString(), false, ErrInvalidState},
		{"unknown", Unknown, uuid.NewString(), false, ErrInvalidState},
		{"bad request ID", NeedsConfirmation, "invalid", false, apperr.ErrInvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := draftFixture(t)
			a.Status = tc.status
			before := a
			now := a.CreatedAt.Add(time.Minute)
			if tc.atExpiry {
				now = a.ExpiresAt
			}
			fresh, err := a.Confirm(tc.requestID, now)
			if fresh || !errors.Is(err, tc.want) || !reflect.DeepEqual(a, before) {
				t.Fatalf("rejected confirmation mutated action: fresh=%v error=%v", fresh, err)
			}
		})
	}
}
