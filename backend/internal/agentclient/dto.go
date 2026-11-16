package agentclient

// Эти DTO описывают только транспортную границу Go -> Python, не доменные модели.
// Доменные типы живут в features; преобразование в эти DTO выполняет адаптер.
type Request struct {
	Version           string           `json:"version"`
	RequestID         string           `json:"request_id"`
	ConversationID    string           `json:"conversation_id"`
	User              UserContext      `json:"user"`
	History           []Message        `json:"history"`
	Message           string           `json:"message"`
	ConfirmedActionID *string          `json:"confirmed_action_id"`
	ExecutionContext  ExecutionContext `json:"execution_context"`
}

type UserContext struct {
	ID         string            `json:"id"`
	Role       string            `json:"role"`
	TeamID     *string           `json:"team_id"`
	Attributes map[string]string `json:"attributes"`
}

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ExecutionContext struct {
	RunToken string `json:"run_token"`
}

type Response struct {
	Version   string      `json:"version"`
	RequestID string      `json:"request_id"`
	Reply     string      `json:"reply"`
	Actions   []Action    `json:"actions"`
	Sources   []Source    `json:"sources"`
	Error     *AgentError `json:"error"`
}

type Action struct {
	ID     string         `json:"id"`
	Tool   string         `json:"tool"`
	Kind   string         `json:"kind"`
	Args   map[string]any `json:"args"`
	Status string         `json:"status"`
	Result map[string]any `json:"result"`
}

type Source struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	URL        *string `json:"url"`
	Snippet    string  `json:"snippet"`
	IsTestData bool    `json:"is_test_data"`
}

type AgentError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}
