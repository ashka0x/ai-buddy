package chat

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
)

func TestHistoryChecksIdentityAndCanonicalizesIDWithoutAgent(t *testing.T) {
	called := 0
	want := []Message{{ID: 1, Role: "user", Content: "previous"}}
	repo := &testConversations{recent: func(_ context.Context, id, owner string) ([]Message, error) {
		called++
		if id != testConversationID || owner != "u-1" {
			t.Fatal("history used an unverified owner or noncanonical UUID")
		}
		return want, nil
	}}
	// Чтение истории не должно обращаться к агенту или токенам.
	s, err := NewService(repo, nil, nil, time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		user, id string
		want     error
	}{
		{"", testConversationID, apperr.ErrUnauthorized},
		{"u-1", "invalid", apperr.ErrInvalidArgument},
	} {
		if _, err := s.History(context.Background(), auth.User{ID: tc.user}, tc.id); !errors.Is(err, tc.want) {
			t.Fatalf("history error = %v, want %v", err, tc.want)
		}
	}
	if called != 0 {
		t.Fatal("invalid requests reached the repository")
	}
	got, err := s.History(context.Background(), auth.User{ID: "u-1"}, strings.ToUpper(testConversationID))
	if err != nil || !reflect.DeepEqual(got, want) || called != 1 {
		t.Fatalf("incorrect history: %v", err)
	}
	repo.recent = func(context.Context, string, string) ([]Message, error) { return nil, apperr.ErrNotFound }
	if _, err := s.History(context.Background(), auth.User{ID: "u-2"}, testConversationID); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatal("ownership error was lost")
	}
}
