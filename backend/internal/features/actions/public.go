package actions

import "encoding/json"

// Card содержит только публичные данные. Владельца и закрытые аргументы
// выполнения не передаём через MCP или в браузер.
type Card struct {
	ID     string          `json:"id"`
	Tool   string          `json:"tool"`
	Kind   string          `json:"kind"`
	Args   json.RawMessage `json:"args"`
	Status Status          `json:"status"`
	Result json.RawMessage `json:"result"`
}

func (a Action) Public() Card {
	return Card{ID: a.ID, Tool: "execute_action", Kind: a.Kind, Args: a.PublicArgs, Status: a.Status, Result: a.Result}
}
