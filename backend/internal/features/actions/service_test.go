package actions

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/google/uuid"
)

type serviceRepository struct {
	Repository
	create  func(context.Context, Action) error
	find    func(context.Context, string, string, string) (Action, error)
	owned   func(context.Context, string, string) (Action, error)
	list    func(context.Context, string, string) ([]Action, error)
	confirm func(context.Context, string, string, string, string, time.Time) (Action, bool, error)
	claim   func(context.Context, string, string, string, string, time.Time) (Action, bool, error)
	finish  func(context.Context, string, string, string, Status, json.RawMessage) (Action, error)
}

func (r serviceRepository) Create(c context.Context, a Action) error { return r.create(c, a) }
func (r serviceRepository) Find(c context.Context, id, u, conv string) (Action, error) {
	return r.find(c, id, u, conv)
}
func (r serviceRepository) FindOwned(c context.Context, id, u string) (Action, error) {
	return r.owned(c, id, u)
}
func (r serviceRepository) List(c context.Context, u, conv string) ([]Action, error) {
	return r.list(c, u, conv)
}
func (r serviceRepository) Confirm(c context.Context, id, u, conv, req string, n time.Time) (Action, bool, error) {
	return r.confirm(c, id, u, conv, req, n)
}
func (r serviceRepository) Claim(c context.Context, id, u, conv, req string, n time.Time) (Action, bool, error) {
	return r.claim(c, id, u, conv, req, n)
}
func (r serviceRepository) Finish(c context.Context, id, u, conv string, st Status, res json.RawMessage) (Action, error) {
	return r.finish(c, id, u, conv, st, res)
}

type leaveFunc func(context.Context, string, string, string) (json.RawMessage, error)

func (f leaveFunc) Submit(c context.Context, id, u, date string) (json.RawMessage, error) {
	return f(c, id, u, date)
}

func TestActionServicePrepareAndScope(t *testing.T) {
	u := auth.User{ID: "u-1", Role: "intern"}
	conv, id := uuid.NewString(), uuid.NewString()
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	repo := serviceRepository{}
	s := NewService(repo, nil, time.Second)
	s.now = func() time.Time { return now }
	for _, tc := range []struct {
		user                    auth.User
		kind, raw, conversation string
		want                    error
	}{
		{auth.User{}, CreateLeaveKind, `{"date":"2026-12-01"}`, conv, apperr.ErrUnauthorized},
		{auth.User{ID: "u-1", Role: "guest"}, CreateLeaveKind, `{"date":"2026-12-01"}`, conv, apperr.ErrForbidden},
		{u, "other", `{}`, conv, apperr.ErrInvalidArgument},
		{u, CreateLeaveKind, `{}`, conv, apperr.ErrInvalidArgument},
		{u, CreateLeaveKind, `{"date":"2026-12-01"}`, "bad", apperr.ErrInvalidArgument},
	} {
		if _, err := s.Prepare(context.Background(), tc.user, tc.conversation, tc.kind, json.RawMessage(tc.raw)); !errors.Is(err, tc.want) {
			t.Fatalf("prepare error %v want %v", err, tc.want)
		}
	}
	var saved Action
	repo.create = func(_ context.Context, a Action) error { saved = a; return nil }
	repo.find = func(_ context.Context, gotID, owner, c string) (Action, error) {
		if gotID != id || owner != u.ID || c != conv {
			t.Fatal("lost scoped lookup")
		}
		return saved, nil
	}
	repo.owned = func(_ context.Context, gotID, owner string) (Action, error) {
		if gotID != id || owner != u.ID {
			t.Fatal("lost owner")
		}
		return saved, nil
	}
	repo.list = func(_ context.Context, owner, c string) ([]Action, error) {
		if owner != u.ID || c != conv {
			t.Fatal("lost list scope")
		}
		return []Action{saved}, nil
	}
	s.repo = repo
	a, err := s.Prepare(context.Background(), u, conv, CreateLeaveKind, json.RawMessage(` { "date" : "2026-12-01" } `))
	if err != nil || a.ID != saved.ID || string(a.Args) != `{"date":"2026-12-01"}` || string(a.PublicArgs) != string(a.Args) {
		t.Fatal("prepare did not save canonical args", err)
	}
	if _, err := s.Get(context.Background(), u, conv, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetOwned(context.Background(), u, id); err != nil {
		t.Fatal(err)
	}
	if list, err := s.List(context.Background(), u, conv); err != nil || len(list) != 1 {
		t.Fatal(err)
	}
	for _, user := range []auth.User{{}, {ID: "u", Role: "guest"}, u} {
		if _, err := s.Get(context.Background(), user, "bad", id); err == nil {
			t.Fatal("invalid get accepted")
		}
		if _, err := s.GetOwned(context.Background(), user, "bad"); err == nil {
			t.Fatal("invalid owned get accepted")
		}
		if _, err := s.List(context.Background(), user, "bad"); err == nil {
			t.Fatal("invalid list accepted")
		}
	}
	repo.create = func(context.Context, Action) error { return apperr.ErrNotFound }
	s.repo = repo
	if _, err := s.Prepare(context.Background(), u, conv, CreateLeaveKind, json.RawMessage(`{"date":"2026-12-01"}`)); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestActionServiceConfirmChecksDateAndUsesScopedRepository(t *testing.T) {
	a := draftFixture(t)
	a.Kind = CreateLeaveKind
	a.Args = json.RawMessage(`{"date":"2026-12-01"}`)
	u := auth.User{ID: a.OwnerID, Role: "intern"}
	req := uuid.NewString()
	repo := serviceRepository{find: func(_ context.Context, id, owner, conv string) (Action, error) {
		if id != a.ID || owner != u.ID || conv != a.ConversationID {
			t.Fatal("lost scope")
		}
		return a, nil
	}}
	called := false
	repo.confirm = func(_ context.Context, id, owner, conv, r string, _ time.Time) (Action, bool, error) {
		called = true
		if r != req {
			t.Fatal("lost confirmation request")
		}
		return a, true, nil
	}
	s := NewService(repo, nil, time.Second)
	s.now = func() time.Time { return a.CreatedAt }
	if _, fresh, err := s.Confirm(context.Background(), u, a.ConversationID, a.ID, req); err != nil || !fresh || !called {
		t.Fatal(err)
	}
	called = false
	s.now = func() time.Time { return time.Date(2026, 12, 2, 0, 0, 0, 0, leaveLocation) }
	if _, _, err := s.Confirm(context.Background(), u, a.ConversationID, a.ID, req); !errors.Is(err, apperr.ErrInvalidArgument) || called {
		t.Fatal("past date confirmed")
	}
	a.ConfirmedAt = &a.CreatedAt
	if _, _, err := s.Confirm(context.Background(), u, a.ConversationID, a.ID, req); err != nil {
		t.Fatal("existing confirmation should be readable", err)
	}
	if _, _, err := s.Confirm(context.Background(), auth.User{}, a.ConversationID, a.ID, req); !errors.Is(err, apperr.ErrUnauthorized) {
		t.Fatal(err)
	}
	if _, _, err := s.Confirm(context.Background(), u, "bad", a.ID, req); !errors.Is(err, apperr.ErrInvalidArgument) {
		t.Fatal(err)
	}
	repo.find = func(context.Context, string, string, string) (Action, error) { return Action{}, apperr.ErrNotFound }
	s.repo = repo
	if _, _, err := s.Confirm(context.Background(), u, a.ConversationID, a.ID, req); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestActionExecutionPersistsKnownAndUnknownOutcomesAfterCancellation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure error
		want    Status
	}{
		{"success", nil, Done}, {"denied", apperr.ErrForbidden, Denied}, {"invalid", apperr.ErrInvalidArgument, Failed}, {"ambiguous", context.DeadlineExceeded, Unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := draftFixture(t)
			a.Kind = CreateLeaveKind
			a.Args = json.RawMessage(`{"date":"2026-12-01"}`)
			u := auth.User{ID: a.OwnerID, Role: "intern"}
			scope := auth.RunScope{UserID: u.ID, ConversationID: a.ConversationID, RequestID: uuid.NewString(), ConfirmedActionID: a.ID}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			repo := serviceRepository{claim: func(_ context.Context, id, owner, conv, req string, _ time.Time) (Action, bool, error) {
				if id != a.ID || owner != u.ID || conv != a.ConversationID || req != scope.RequestID {
					t.Fatal("lost execution scope")
				}
				return a, true, nil
			}}
			repo.finish = func(c context.Context, id, owner, conv string, status Status, res json.RawMessage) (Action, error) {
				if c.Err() != nil || status != tc.want || id != a.ID || owner != u.ID || conv != a.ConversationID || !json.Valid(res) {
					t.Fatal("outcome was not finalized independently of cancellation")
				}
				if _, ok := c.Deadline(); !ok {
					t.Fatal("unbounded finalization")
				}
				a.Status = status
				a.Result = res
				return a, nil
			}
			s := NewService(repo, leaveFunc(func(_ context.Context, id, owner, date string) (json.RawMessage, error) {
				if id != a.ID || owner != u.ID || date != "2026-12-01" {
					t.Fatal("execution used wrong arguments")
				}
				cancel()
				return json.RawMessage(`{"status":"submitted"}`), tc.failure
			}), time.Second)
			s.now = func() time.Time { return a.CreatedAt }
			got, err := s.Execute(ctx, u, scope, a.ID)
			if err != nil || got.Status != tc.want {
				t.Fatalf("outcome %+v, %v", got, err)
			}
		})
	}
}

func TestActionExecutionRejectsScopeAndNeverRepeatsClaimedAction(t *testing.T) {
	a := draftFixture(t)
	u := auth.User{ID: a.OwnerID, Role: "intern"}
	scope := auth.RunScope{UserID: u.ID, ConversationID: a.ConversationID, RequestID: uuid.NewString(), ConfirmedActionID: a.ID}
	s := NewService(serviceRepository{}, nil, time.Second)
	for _, tc := range []struct {
		user  auth.User
		scope auth.RunScope
		id    string
		want  error
	}{
		{auth.User{}, scope, a.ID, apperr.ErrUnauthorized},
		{u, scope, "bad", apperr.ErrInvalidArgument},
		{u, auth.RunScope{UserID: u.ID, ConversationID: a.ConversationID, RequestID: scope.RequestID}, a.ID, apperr.ErrForbidden},
		{u, auth.RunScope{UserID: "other", ConversationID: a.ConversationID, RequestID: scope.RequestID, ConfirmedActionID: a.ID}, a.ID, apperr.ErrForbidden},
	} {
		if _, err := s.Execute(context.Background(), tc.user, tc.scope, tc.id); !errors.Is(err, tc.want) {
			t.Fatal(err)
		}
	}
	s.repo = serviceRepository{claim: func(context.Context, string, string, string, string, time.Time) (Action, bool, error) {
		return a, false, nil
	}}
	if got, err := s.Execute(context.Background(), u, scope, a.ID); err != nil || got.ID != a.ID {
		t.Fatal("repeat should return persisted action", err)
	}
	s.repo = serviceRepository{claim: func(context.Context, string, string, string, string, time.Time) (Action, bool, error) {
		return Action{}, false, ErrConfirmationRequired
	}}
	if _, err := s.Execute(context.Background(), u, scope, a.ID); !errors.Is(err, ErrConfirmationRequired) {
		t.Fatal(err)
	}
}
