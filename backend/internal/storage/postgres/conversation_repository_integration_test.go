//go:build integration

package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/config"
	"github.com/ashka0x/ai-buddy/backend/internal/features/chat"
	"github.com/google/uuid"
)

// Требует применённых миграций и явного TEST_POSTGRES_INTEGRATION=1.
// Создаёт только собственные UUID-фикстуры и удаляет их при завершении.
func TestConversationRepositoryIntegration(t *testing.T) {
	if os.Getenv("TEST_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set TEST_POSTGRES_INTEGRATION=1 to test a migrated local database")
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
	repo := NewConversationRepository(pool, cfg.PostgresQueryTimeout)
	ownerA, ownerB := "test-chat-"+uuid.NewString(), "test-chat-"+uuid.NewString()
	t.Cleanup(func() {
		cleanup, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanup, `DELETE FROM ai_buddy.conversations WHERE owner_id IN ($1, $2)`, ownerA, ownerB); err != nil {
			t.Errorf("clean test conversations: %v", err)
		}
		if _, err := pool.Exec(cleanup, `DELETE FROM ai_buddy.users WHERE id IN ($1, $2)`, ownerA, ownerB); err != nil {
			t.Errorf("clean test users: %v", err)
		}
	})
	for _, owner := range []string{ownerA, ownerB} {
		_, err := pool.Exec(ctx, `
			INSERT INTO ai_buddy.users (id, login, role, password_salt, password_hash)
			VALUES ($1, $1, 'intern', $2, $3)
		`, owner, make([]byte, 16), make([]byte, 32))
		if err != nil {
			t.Fatal(err)
		}
	}
	a, err := repo.CreateConversation(ctx, uuid.NewString(), ownerA)
	if err != nil {
		t.Fatal(err)
	}
	b, err := repo.CreateConversation(ctx, uuid.NewString(), ownerB)
	if err != nil {
		t.Fatal(err)
	}
	if a.OwnerID != ownerA || b.OwnerID != ownerB || a.CreatedAt.IsZero() || a.UpdatedAt.IsZero() {
		t.Fatal("invalid stored conversation")
	}

	// Чужие диалоги не попадают ни в список, ни в чтение/запись истории.
	list, err := repo.ListConversations(ctx, ownerA)
	if err != nil || len(list) != 1 || list[0].ID != a.ID {
		t.Fatalf("owner list isolation failed: %v", err)
	}
	if _, err := repo.FindConversation(ctx, a.ID, ownerB); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatal("foreign conversation lookup was accepted")
	}
	if _, err := repo.RecentMessages(ctx, a.ID, ownerB); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatal("foreign history lookup was accepted")
	}
	if err := repo.SaveExchange(ctx, a.ID, ownerB, "foreign question", chat.AssistantReply{RequestID: uuid.NewString(), Content: "foreign answer"}); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatal("foreign message write was accepted")
	}
	history, err := repo.RecentMessages(ctx, a.ID, ownerA)
	if err != nil || history == nil || len(history) != 0 {
		t.Fatalf("new conversation must have empty history: %v", err)
	}
	requestID, sourceURL := uuid.NewString(), "https://example.test/docs"
	sources := []chat.Source{{ID: "doc-1", Title: "Guide", URL: &sourceURL, Snippet: "Excerpt", IsTestData: true}}
	if err := repo.SaveExchange(ctx, a.ID, ownerA, "question", chat.AssistantReply{RequestID: requestID, Content: "answer", Sources: sources}); err != nil {
		t.Fatal(err)
	}
	history, err = repo.RecentMessages(ctx, a.ID, ownerA)
	if err != nil || len(history) != 2 || history[0].Role != "user" || history[1].Role != "assistant" ||
		history[0].Content != "question" || history[1].Content != "answer" || history[0].ID >= history[1].ID {
		t.Fatalf("saved pair or chronological ordering is incorrect: %v", err)
	}
	for _, message := range history {
		if message.RequestID == nil || *message.RequestID != requestID || message.Error != nil {
			t.Fatalf("request correlation or empty error was lost: %+v", message)
		}
	}
	if history[0].Sources == nil || len(history[0].Sources) != 0 || !reflect.DeepEqual(history[1].Sources, sources) {
		t.Fatalf("source metadata did not survive storage: %+v", history)
	}
	savedHistory := history
	before, err := repo.FindConversation(ctx, a.ID, ownerA)
	if err != nil {
		t.Fatal(err)
	}

	// Второй INSERT нарушает CHECK: первый INSERT и UPDATE должны откатиться.
	if err := repo.SaveExchange(ctx, a.ID, ownerA, "must roll back", chat.AssistantReply{RequestID: uuid.NewString(), Content: ""}); err == nil {
		t.Fatal("invalid assistant message was accepted")
	}
	history, err = repo.RecentMessages(ctx, a.ID, ownerA)
	if err != nil || len(history) != 2 || history[0].Content != "question" || history[1].Content != "answer" {
		t.Fatalf("failed exchange left partial messages: %v", err)
	}
	if !reflect.DeepEqual(history, savedHistory) {
		t.Fatal("failed exchange changed stored metadata")
	}
	after, err := repo.FindConversation(ctx, a.ID, ownerA)
	if err != nil || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatal("failed exchange changed updated_at")
	}

	// Добавляем больше 20 сообщений и проверяем выбор последних, а не первых.
	for i := range 12 {
		if err := repo.SaveExchange(ctx, b.ID, ownerB, fmt.Sprintf("question-%02d", i), chat.AssistantReply{RequestID: uuid.NewString(), Content: fmt.Sprintf("answer-%02d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	history, err = repo.RecentMessages(ctx, b.ID, ownerB)
	if err != nil || len(history) != 20 {
		t.Fatalf("expected 20 recent messages: %v", err)
	}
	for i, message := range history {
		role, content := "user", fmt.Sprintf("question-%02d", i/2+2)
		if i%2 == 1 {
			role, content = "assistant", fmt.Sprintf("answer-%02d", i/2+2)
		}
		if message.Role != role || message.Content != content || message.ConversationID != b.ID || message.CreatedAt.IsZero() {
			t.Fatalf("incorrect recent message at position %d", i)
		}
	}

	t.Run("legacy and controlled-error metadata", func(t *testing.T) {
		conversation, err := repo.CreateConversation(ctx, uuid.NewString(), ownerA)
		if err != nil {
			t.Fatal(err)
		}
		// Старые записи не имеют request_id и используют default источников.
		if _, err := pool.Exec(ctx, `INSERT INTO ai_buddy.messages (conversation_id, role, content) VALUES ($1, 'assistant', 'legacy answer')`, conversation.ID); err != nil {
			t.Fatal(err)
		}
		failure := &chat.ReplyError{Code: "llm_timeout", Message: "Try later", Retryable: true}
		runID := uuid.NewString()
		if err := repo.SaveExchange(ctx, conversation.ID, ownerA, "another question", chat.AssistantReply{RequestID: runID, Content: "Try later", Error: failure}); err != nil {
			t.Fatal(err)
		}
		messages, err := repo.RecentMessages(ctx, conversation.ID, ownerA)
		if err != nil || len(messages) != 3 {
			t.Fatalf("read legacy/error messages: count=%d error=%v", len(messages), err)
		}
		legacy, reply := messages[0], messages[2]
		if legacy.RequestID != nil || legacy.Sources == nil || len(legacy.Sources) != 0 || legacy.Error != nil {
			t.Fatalf("legacy defaults changed: %+v", legacy)
		}
		if reply.RequestID == nil || *reply.RequestID != runID || reply.Sources == nil || len(reply.Sources) != 0 || !reflect.DeepEqual(reply.Error, failure) {
			t.Fatalf("controlled error did not survive storage: %+v", reply)
		}
		for _, query := range []string{
			`UPDATE ai_buddy.messages SET sources = '{}'::jsonb WHERE id = $1`,
			`UPDATE ai_buddy.messages SET agent_error = '[]'::jsonb WHERE id = $1`,
		} {
			if _, err := pool.Exec(ctx, query, reply.ID); err == nil {
				t.Fatal("invalid metadata shape passed the database constraint")
			}
		}
	})
}
