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
}
