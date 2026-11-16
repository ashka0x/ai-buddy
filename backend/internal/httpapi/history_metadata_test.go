package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/ashka0x/ai-buddy/backend/internal/features/chat"
)

type metadataHistoryService struct {
	chatServiceStub
	messages []chat.Message
}

func (s *metadataHistoryService) History(context.Context, auth.User, string) ([]chat.Message, error) {
	return s.messages, nil
}

func TestHistoryRestoresMetadataAndSupportsLegacyMessages(t *testing.T) {
	requestID, link := "123e4567-e89b-42d3-a456-426614174000", "https://example.test/docs"
	source := chat.Source{ID: "doc-1", Title: "Guide", URL: &link, Snippet: "Excerpt", IsTestData: true}
	failure := &chat.ReplyError{Code: "llm_timeout", Message: "Try later", Retryable: true}
	s := &metadataHistoryService{messages: []chat.Message{
		{ID: 1, Role: "user", Content: "old question"},
		{ID: 2, Role: "assistant", Content: "Try later", RequestID: &requestID, Sources: []chat.Source{source}, Error: failure},
	}}
	r := httptest.NewRequest("GET", "/api/conversations/conversation/messages", nil)
	r.SetPathValue("id", "conversation")
	r = r.WithContext(auth.WithUser(r.Context(), auth.User{ID: "u-1"}))
	w := httptest.NewRecorder()
	NewChatHandler(s).History(w, r)
	var response struct {
		Messages []struct {
			Content   string           `json:"content"`
			RequestID *string          `json:"request_id"`
			Sources   []chat.Source    `json:"sources"`
			Error     *chat.ReplyError `json:"error"`
		} `json:"messages"`
	}
	if w.Code != 200 {
		t.Fatalf("history status: %d", w.Code)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Messages) != 2 {
		t.Fatalf("unexpected history: %s", w.Body.String())
	}
	old, reply := response.Messages[0], response.Messages[1]
	if old.Sources == nil || len(old.Sources) != 0 || old.RequestID != nil || old.Error != nil {
		t.Fatal("legacy message defaults lost")
	}
	if reply.Content != "Try later" || reply.RequestID == nil || *reply.RequestID != requestID ||
		!reflect.DeepEqual(reply.Sources, []chat.Source{source}) || reply.Error == nil || *reply.Error != *failure {
		t.Fatalf("stored reply metadata not restored: %s", w.Body.String())
	}
}
