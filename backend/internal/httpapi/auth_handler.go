package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/ashka0x/ai-buddy/backend/internal/ctxlog"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/ashka0x/ai-buddy/backend/internal/httpresp"
	"github.com/ashka0x/ai-buddy/backend/internal/middleware"
)

type AuthService interface {
	Login(ctx context.Context, login string, password string) (auth.LoginResult, error)

	Authenticate(ctx context.Context, token string) (auth.User, error)

	Logout(ctx context.Context, token string) error
}

type AuthHandler struct {
	service AuthService
}

func NewAuthHandler(service AuthService) *AuthHandler {
	return &AuthHandler{
		service: service,
	}
}

type userResponse struct {
	ID     string  `json:"id"`
	Role   string  `json:"role"`
	TeamID *string `json:"team_id"`
}

func publicUser(user auth.User) userResponse {
	return userResponse{
		ID:     user.ID,
		Role:   user.Role,
		TeamID: user.TeamID,
	}
}

func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		httpresp.RespondError(
			r.Context(), w, apperr.ErrInvalidArgument,
			"Content-Type must be application/json",
		)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)

	var body struct {
		Login    string `json:"login"`
		Password string `json:"password"`
	}

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	err = decoder.Decode(&body)
	if err == nil {
		// После первого объекта допускаются только пробелы и конец тела.
		if trailing := decoder.Decode(new(any)); trailing != io.EOF {
			if trailing == nil {
				trailing = apperr.ErrInvalidArgument
			}
			err = trailing
		}
	}

	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpresp.RespondError(
				r.Context(), w, apperr.ErrPayloadTooLarge,
				"request body is too large",
			)
		} else {
			httpresp.RespondError(
				r.Context(), w, apperr.ErrInvalidArgument,
				"invalid login request",
			)
		}
		return
	}

	result, err := h.service.Login(r.Context(), body.Login, body.Password)
	if err != nil {
		authError(w, r, err, "invalid login or password")
		return
	}

	response := struct {
		AccessToken string       `json:"access_token"`
		TokenType   string       `json:"token_type"`
		ExpiresAt   time.Time    `json:"expires_at"`
		User        userResponse `json:"user"`
	}{
		AccessToken: result.AccessToken,
		TokenType:   "Bearer",
		ExpiresAt:   result.ExpiresAt,
		User:        publicUser(result.User),
	}

	writeAuthJSON(w, r, response)
}

func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		authError(w, r, apperr.ErrUnauthorized, "authentication required")
		return
	}

	writeAuthJSON(w, r, publicUser(user))
}

func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	err := h.service.Logout(r.Context(), middleware.BearerToken(r))
	if err != nil {
		authError(w, r, err, "logout failed")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func authError(
	w http.ResponseWriter,
	r *http.Request,
	err error,
	message string,
) {
	if errors.Is(err, apperr.ErrUnauthorized) {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}

	httpresp.RespondError(r.Context(), w, err, message)
}

func writeAuthJSON(w http.ResponseWriter, r *http.Request, body any) {
	if err := httpresp.RespondJSON(w, http.StatusOK, body); err != nil {
		ctxlog.FromContext(r.Context()).Error(
			"write auth response", "error", err,
		)
	}
}
