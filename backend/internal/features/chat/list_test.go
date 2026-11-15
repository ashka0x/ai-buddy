package chat

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
)

func TestListConversationsUsesVerifiedOwnerWithoutAgent(t *testing.T) {
	calls := 0
	want := []Conversation{{ID: "newer", OwnerID: "u-1"}, {ID: "older", OwnerID: "u-1"}}
	repo := &testConversations{list: func(_ context.Context, owner string) ([]Conversation, error) {
		calls++
		if owner != "u-1" {
			t.Fatal("incorrect owner passed to repository")
		}
		return want, nil
	}}
	s, err := NewService(repo, nil, nil, time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListConversations(context.Background(), auth.User{}); !errors.Is(err, apperr.ErrUnauthorized) || calls != 0 {
		t.Fatal("anonymous user reached the repository")
	}
	got, err := s.ListConversations(context.Background(), auth.User{ID: "u-1"})
	if err != nil || calls != 1 || !reflect.DeepEqual(got, want) {
		t.Fatalf("invalid conversation list: %v", err)
	}
	failure := errors.New("database failure")
	repo.list = func(context.Context, string) ([]Conversation, error) { return nil, failure }
	if _, err := s.ListConversations(context.Background(), auth.User{ID: "u-1"}); !errors.Is(err, failure) {
		t.Fatal("database failure was swallowed")
	}
}
