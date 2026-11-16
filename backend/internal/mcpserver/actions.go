package mcpserver

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/features/actions"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type actionEnvelope struct {
	OK     bool          `json:"ok"`
	Action *actions.Card `json:"action"`
	Error  *toolError    `json:"error"`
}
type toolError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
	Details   []any  `json:"details"`
}

func actionResult(a actions.Action, err error) *mcp.CallToolResult {
	body := actionEnvelope{OK: err == nil}
	if a.ID != "" {
		card := a.Public()
		body.Action = &card
	}
	if err != nil {
		code, message := "internal_error", "Action service unavailable"
		switch {
		case errors.Is(err, apperr.ErrNotFound):
			code, message = "action_not_found", "Action not found"
		case errors.Is(err, apperr.ErrForbidden), errors.Is(err, apperr.ErrUnauthorized):
			code, message = "permission_denied", "Tool access denied"
		case errors.Is(err, apperr.ErrInvalidArgument):
			code, message = "invalid_arguments", "Expected create_leave with one valid date (YYYY-MM-DD), today or later in UTC+03:00"
		case errors.Is(err, actions.ErrExpired):
			code, message = "action_expired", "Action expired"
		case errors.Is(err, actions.ErrConfirmationRequired):
			code, message = "confirmation_required", "Confirm the action in the application first"
		case errors.Is(err, actions.ErrInvalidState):
			code, message = "invalid_action_state", "Action cannot be executed in this state"
		}
		body.Error = &toolError{Code: code, Message: message, Details: []any{}}
	}
	data, marshalErr := json.Marshal(body)
	if marshalErr != nil {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: `{"ok":false,"action":null,"error":{"code":"internal_error","message":"Invalid stored action","retryable":false,"details":[]}}`}}}
	}
	return &mcp.CallToolResult{IsError: err != nil, StructuredContent: json.RawMessage(data), Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}
}

func registerActions(server *mcp.Server, tokens RunTokens, users Users, service *actions.Service, token string) {
	for _, name := range []string{"prepare_action", "get_action", "execute_action"} {
		properties := map[string]any{"action_id": map[string]any{"type": "string"}}
		required := []string{"action_id"}
		description := "Read the saved public action, scoped to the authenticated user and conversation."
		if name == "prepare_action" {
			properties = map[string]any{"kind": map[string]any{"type": "string", "enum": []string{actions.CreateLeaveKind}}, "args": map[string]any{"type": "object", "properties": map[string]any{"date": map[string]any{"type": "string", "description": "One calendar day YYYY-MM-DD, today or later in UTC+03:00"}}, "required": []string{"date"}, "additionalProperties": false}}
			required = []string{"kind", "args"}
			description = "Prepare a synthetic one-day leave request. Ask the user for a date first. Does not submit; explicit UI confirmation is required."
		} else if name == "execute_action" {
			description = "Submit only the action explicitly confirmed in this run, using its saved arguments. Never repeat after an unknown outcome."
		}
		server.AddTool(&mcp.Tool{
			Name:        name,
			Description: description,
			InputSchema: map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false},
			OutputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"ok": map[string]any{"type": "boolean"}, "action": map[string]any{"type": []string{"object", "null"}}, "error": map[string]any{"type": []string{"object", "null"}}},
				"required":             []string{"ok", "action", "error"},
				"additionalProperties": false,
			},
		}, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			run, err := tokens.AuthorizeTool(ctx, token, name)
			if err != nil {
				return actionResult(actions.Action{}, apperr.ErrForbidden), nil
			}
			user, err := users.FindUser(ctx, run.Scope.UserID)
			if err != nil || user.ID != run.Scope.UserID {
				return actionResult(actions.Action{}, apperr.ErrForbidden), nil
			}
			var fields map[string]json.RawMessage
			if json.Unmarshal(request.Params.Arguments, &fields) != nil || fields == nil || len(fields) != len(required) {
				return actionResult(actions.Action{}, apperr.ErrInvalidArgument), nil
			}
			for _, field := range required {
				if _, ok := fields[field]; !ok {
					return actionResult(actions.Action{}, apperr.ErrInvalidArgument), nil
				}
			}
			var a actions.Action
			if name == "prepare_action" {
				var kind string
				if json.Unmarshal(fields["kind"], &kind) != nil {
					return actionResult(a, apperr.ErrInvalidArgument), nil
				}
				a, err = service.Prepare(ctx, user, run.Scope.ConversationID, kind, fields["args"])
			} else {
				var id string
				if json.Unmarshal(fields["action_id"], &id) != nil {
					return actionResult(a, apperr.ErrInvalidArgument), nil
				}
				if name == "get_action" {
					a, err = service.Get(ctx, user, run.Scope.ConversationID, id)
				} else {
					a, err = service.Execute(ctx, user, run.Scope, id)
				}
			}
			return actionResult(a, err), nil
		})
	}
}
