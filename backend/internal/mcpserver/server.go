// Package mcpserver предоставляет Python-агенту инструменты Go через MCP.
// Пользователь определяется по run_token, а не по аргументам инструмента.
package mcpserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
	"github.com/ashka0x/ai-buddy/backend/internal/features/actions"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/ashka0x/ai-buddy/backend/internal/httpresp"
	"github.com/ashka0x/ai-buddy/backend/internal/middleware"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type RunTokens interface {
	Authenticate(context.Context, string) (auth.RunToken, error)

	AuthorizeTool(context.Context, string, string) (auth.RunToken, error)
}

type Users interface {
	FindUser(context.Context, string) (auth.User, error)
}

type currentUser struct {
	ID     string  `json:"id"`
	Role   string  `json:"role"`
	TeamID *string `json:"team_id"`
}

// NewHandler проверяет run_token для каждого HTTP-запроса и повторно при вызове
// инструмента, чтобы учесть отзыв или истечение токена после входной проверки.
func NewHandler(tokens RunTokens, users Users, actionServices ...*actions.Service) http.Handler {
	transport := mcp.NewStreamableHTTPHandler(
		func(r *http.Request) *mcp.Server {
			// Отдельный сервер на HTTP-запрос.
			// Токен захватывается только обработчиком этого запроса.
			token := middleware.BearerToken(r)

			server := mcp.NewServer(
				&mcp.Implementation{
					Name:    "ai-buddy-backend",
					Version: "1.0.0",
				},
				&mcp.ServerOptions{
					SupportedProtocolVersions: []string{"2026-07-28"},
				},
			)

			mcp.AddTool(
				server,
				&mcp.Tool{
					Name: "get_current_user",
					Description: "Return the authenticated user. " +
						"Identity comes from the run token.",
					InputSchema: map[string]any{
						"type":                 "object",
						"properties":           map[string]any{},
						"additionalProperties": false,
					},
					OutputSchema: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"id": map[string]any{
								"type": "string",
							},
							"role": map[string]any{
								"type": "string",
							},
							"team_id": map[string]any{
								"type": []string{"string", "null"},
							},
						},
						"required": []string{
							"id", "role", "team_id",
						},
						"additionalProperties": false,
					},
				},
				func(
					ctx context.Context,
					_ *mcp.CallToolRequest,
					_ struct{},
				) (*mcp.CallToolResult, currentUser, error) {
					run, err := tokens.AuthorizeTool(
						ctx, token, "get_current_user",
					)
					if err != nil {
						ctxlog.FromContext(ctx).Warn(
							"MCP tool authorization failed",
							"error", err,
						)
						return nil, currentUser{},
							errors.New("tool access denied")
					}

					user, err := users.FindUser(ctx, run.Scope.UserID)
					if err != nil || user.ID != run.Scope.UserID {
						ctxlog.FromContext(ctx).Error(
							"MCP user lookup failed",
							"error", err,
						)
						return nil, currentUser{},
							errors.New("current user unavailable")
					}

					return nil, currentUser{
						ID:     user.ID,
						Role:   user.Role,
						TeamID: user.TeamID,
					}, nil
				},
			)

			if len(actionServices) > 0 && actionServices[0] != nil {
				registerActions(server, tokens, users, actionServices[0], token)
			}
			return server
		},
		&mcp.StreamableHTTPOptions{
			Stateless:                    true,
			JSONResponse:                 true,
			MaxRequestBodyBytes:          1 << 20,
			PropagateRequestCancellation: true,
		},
	)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")

		_, err := tokens.Authenticate(
			r.Context(), middleware.BearerToken(r),
		)
		if err != nil {
			if errors.Is(err, apperr.ErrUnauthorized) {
				w.Header().Set("WWW-Authenticate", "Bearer")
			}

			httpresp.RespondError(
				r.Context(), w, err, "MCP authentication required",
			)
			return
		}

		transport.ServeHTTP(w, r)
	})
}
