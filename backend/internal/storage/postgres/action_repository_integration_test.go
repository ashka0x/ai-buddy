//go:build integration

package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/config"
	"github.com/ashka0x/ai-buddy/backend/internal/corporate"
	"github.com/ashka0x/ai-buddy/backend/internal/features/actions"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/google/uuid"
)

// Требует миграции 000004 и явного TEST_POSTGRES_INTEGRATION=1.
// При обычном go test ./... не подключается к БД.
func TestActionRepositoryIntegration(t *testing.T) {
	if os.Getenv("TEST_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set TEST_POSTGRES_INTEGRATION=1 to test migrated PostgreSQL")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := NewPool(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ownerA, ownerB := "test-action-"+uuid.NewString(), "test-action-"+uuid.NewString()
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := pool.Exec(cleanup, `DELETE FROM ai_buddy.conversations WHERE owner_id IN ($1, $2)`, ownerA, ownerB); err != nil {
			t.Error(err)
		}
		if _, err := pool.Exec(cleanup, `DELETE FROM ai_buddy.users WHERE id IN ($1, $2)`, ownerA, ownerB); err != nil {
			t.Error(err)
		}
	})
	for _, owner := range []string{ownerA, ownerB} {
		if _, err := pool.Exec(ctx, `INSERT INTO ai_buddy.users (id, login, role, password_salt, password_hash) VALUES ($1, $1, 'intern', $2, $3)`, owner, make([]byte, 16), make([]byte, 32)); err != nil {
			t.Fatal(err)
		}
	}
	conversations := NewConversationRepository(pool, cfg.PostgresQueryTimeout)
	ca, err := conversations.CreateConversation(ctx, uuid.NewString(), ownerA)
	if err != nil {
		t.Fatal(err)
	}
	cb, err := conversations.CreateConversation(ctx, uuid.NewString(), ownerB)
	if err != nil {
		t.Fatal(err)
	}
	repo := NewActionRepository(pool, cfg.PostgresQueryTimeout)
	makeDraft := func(owner, conversation string, now time.Time) actions.Action {
		t.Helper()
		a, err := actions.NewDraft(owner, conversation, "test_operation", json.RawMessage(`{"private":"value"}`), json.RawMessage(`{"description":"test"}`), now)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	a := makeDraft(ownerA, ca.ID, now)
	if err := repo.Create(ctx, a); err != nil {
		t.Fatal(err)
	}
	stored, err := repo.Find(ctx, a.ID, ownerA, ca.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ID != a.ID || stored.OwnerID != ownerA || stored.ConversationID != ca.ID || stored.Status != actions.NeedsConfirmation || !stored.ExpiresAt.Equal(a.ExpiresAt) || stored.ConfirmedAt != nil || stored.Result != nil {
		t.Fatalf("invalid stored draft: %+v", stored)
	}
	var private, public map[string]string
	if json.Unmarshal(stored.Args, &private) != nil || json.Unmarshal(stored.PublicArgs, &public) != nil || private["private"] != "value" || public["description"] != "test" {
		t.Fatal("private/public arguments were not preserved")
	}
	for _, scope := range []struct{ owner, conversation string }{{ownerB, ca.ID}, {ownerA, cb.ID}} {
		if _, err := repo.Find(ctx, a.ID, scope.owner, scope.conversation); !errors.Is(err, apperr.ErrNotFound) {
			t.Fatal("foreign scope read the action")
		}
		if _, _, err := repo.Confirm(ctx, a.ID, scope.owner, scope.conversation, uuid.NewString(), now.Add(time.Minute)); !errors.Is(err, apperr.ErrNotFound) {
			t.Fatal("foreign scope confirmed the action")
		}
	}
	if err := repo.Create(ctx, makeDraft(ownerB, ca.ID, now)); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatal("action created for another user's conversation")
	}

	t.Run("concurrent confirmation has one winner", func(t *testing.T) {
		type outcome struct {
			action actions.Action
			fresh  bool
			err    error
		}
		results := make(chan outcome, 12)
		start := make(chan struct{})
		for range 12 {
			go func() {
				<-start
				action, fresh, err := repo.Confirm(ctx, a.ID, ownerA, ca.ID, uuid.NewString(), now.Add(time.Minute))
				results <- outcome{action, fresh, err}
			}()
		}
		close(start)
		freshCount := 0
		var confirmedRequest string
		for range 12 {
			result := <-results
			if result.err != nil {
				t.Errorf("confirm: %v", result.err)
				continue
			}
			if result.fresh {
				freshCount++
			}
			if result.action.ConfirmedRequestID == nil {
				t.Error("confirmation has no request ID")
				continue
			}
			if confirmedRequest == "" {
				confirmedRequest = *result.action.ConfirmedRequestID
			}
			if *result.action.ConfirmedRequestID != confirmedRequest || result.action.Status != actions.NeedsConfirmation || !result.action.ExpiresAt.Equal(a.ExpiresAt) {
				t.Error("confirmation changed request, status or expiry")
			}
		}
		if freshCount != 1 {
			t.Fatalf("first confirmations = %d, want 1", freshCount)
		}
		before, err := repo.Find(ctx, a.ID, ownerA, ca.ID)
		if err != nil {
			t.Fatal(err)
		}
		after, fresh, err := repo.Confirm(ctx, a.ID, ownerA, ca.ID, uuid.NewString(), a.ExpiresAt.Add(time.Hour))
		if err != nil || fresh || !reflect.DeepEqual(before, after) {
			t.Fatal("repeat confirm changed an existing confirmation")
		}
	})

	t.Run("expired draft cannot be confirmed", func(t *testing.T) {
		expired := makeDraft(ownerA, ca.ID, now.Add(-time.Hour))
		if err := repo.Create(ctx, expired); err != nil {
			t.Fatal(err)
		}
		if _, fresh, err := repo.Confirm(ctx, expired.ID, ownerA, ca.ID, uuid.NewString(), now); !errors.Is(err, actions.ErrExpired) || fresh {
			t.Fatalf("expired confirmation: fresh=%v err=%v", fresh, err)
		}
		current, err := repo.Find(ctx, expired.ID, ownerA, ca.ID)
		if err != nil || current.ConfirmedAt != nil || current.ConfirmedRequestID != nil {
			t.Fatal("failed confirmation modified the draft")
		}
	})

	t.Run("execution scope and concurrent idempotent submission", func(t *testing.T) {
		service := actions.NewService(repo, corporate.NewLeaveMock(pool, cfg.PostgresQueryTimeout), cfg.PostgresQueryTimeout)
		user := auth.User{ID: ownerA, Role: "intern"}
		date := now.Add(48 * time.Hour).Format(time.DateOnly)
		draft, err := service.Prepare(ctx, user, ca.ID, actions.CreateLeaveKind, json.RawMessage(`{"date":"`+date+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		requestID := uuid.NewString()
		if _, _, err := repo.Claim(ctx, draft.ID, ownerA, ca.ID, requestID, now); !errors.Is(err, actions.ErrConfirmationRequired) {
			t.Fatal("unconfirmed action executed", err)
		}
		if _, _, err := repo.Claim(ctx, draft.ID, ownerB, ca.ID, requestID, now); !errors.Is(err, apperr.ErrNotFound) {
			t.Fatal("foreign owner claimed action", err)
		}
		if _, _, err := service.Confirm(ctx, user, ca.ID, draft.ID, requestID); err != nil {
			t.Fatal(err)
		}
		if _, _, err := repo.Claim(ctx, draft.ID, ownerA, ca.ID, uuid.NewString(), now); !errors.Is(err, apperr.ErrForbidden) {
			t.Fatal("wrong run executed action", err)
		}
		if _, _, err := repo.Claim(ctx, draft.ID, ownerA, ca.ID, requestID, draft.ExpiresAt); !errors.Is(err, actions.ErrExpired) {
			t.Fatal("expired action claimed", err)
		}
		scope := auth.RunScope{UserID: ownerA, ConversationID: ca.ID, RequestID: requestID, ConfirmedActionID: draft.ID}
		type outcome struct {
			a   actions.Action
			err error
		}
		results := make(chan outcome, 12)
		start := make(chan struct{})
		for range 12 {
			go func() { <-start; a, err := service.Execute(ctx, user, scope, draft.ID); results <- outcome{a, err} }()
		}
		close(start)
		for range 12 {
			got := <-results
			if got.err != nil || (got.a.Status != actions.Running && got.a.Status != actions.Done) {
				t.Errorf("concurrent execute status=%s err=%v", got.a.Status, got.err)
			}
		}
		done, err := service.Execute(ctx, user, scope, draft.ID)
		if err != nil || done.Status != actions.Done {
			t.Fatal("result not durable", err)
		}
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM ai_buddy.mock_leave_requests WHERE action_id=$1`, draft.ID).Scan(&count); err != nil || count != 1 {
			t.Fatal("duplicate submission", err)
		}
		mock := corporate.NewLeaveMock(pool, cfg.PostgresQueryTimeout)
		if _, err := mock.Submit(ctx, draft.ID, ownerA, date); err != nil {
			t.Fatal("mock lost idempotency", err)
		}
		if _, err := mock.Submit(ctx, draft.ID, ownerB, date); err == nil {
			t.Fatal("mock allowed replacement owner")
		}
		if _, err := repo.Finish(ctx, draft.ID, ownerA, ca.ID, actions.Done, json.RawMessage(`{"changed":true}`)); !errors.Is(err, apperr.ErrNotFound) {
			t.Fatal("terminal result overwritten", err)
		}
		if _, err := repo.Finish(ctx, draft.ID, ownerA, ca.ID, actions.Running, json.RawMessage(`{}`)); !errors.Is(err, apperr.ErrInvalidArgument) {
			t.Fatal(err)
		}
		if _, err := repo.Finish(ctx, draft.ID, ownerA, ca.ID, actions.Done, json.RawMessage(`null`)); !errors.Is(err, apperr.ErrInvalidArgument) {
			t.Fatal(err)
		}
		if _, err := repo.FindOwned(ctx, draft.ID, ownerB); !errors.Is(err, apperr.ErrNotFound) {
			t.Fatal("foreign read allowed", err)
		}
		if _, err := repo.List(ctx, ownerB, ca.ID); !errors.Is(err, apperr.ErrNotFound) {
			t.Fatal("foreign list allowed", err)
		}
		if list, err := repo.List(ctx, ownerA, ca.ID); err != nil || len(list) < 1 {
			t.Fatal("list missing saved actions", err)
		}
	})
}
