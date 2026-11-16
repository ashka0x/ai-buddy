package chat

import (
	"time"
)

const MaxHistoryMessages = 20
const MaxListedConversations = 50

type Conversation struct {
	ID        string
	OwnerID   string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type Message struct {
	ID             int64
	ConversationID string
	Role           string
	Content        string
	CreatedAt      time.Time
	RequestID      *string
	Sources        []Source
	Error          *ReplyError
}

// Эти типы принадлежат истории приложения; DTO Python остаются в agentclient.
type Source struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	URL        *string `json:"url"`
	Snippet    string  `json:"snippet"`
	IsTestData bool    `json:"is_test_data"`
}

type ReplyError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

type AssistantReply struct {
	RequestID string
	Content   string
	Sources   []Source
	Error     *ReplyError
}
