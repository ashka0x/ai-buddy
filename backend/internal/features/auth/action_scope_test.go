package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
	"github.com/google/uuid"
)

func TestActionRunScopesSeparatePreparationAndConfirmedExecution(t *testing.T) {
	s, _ := newRunTokenTestService()
	normal := runScopeFixture()
	normal.AllowedTools = []string{"get_current_user", "prepare_action", "get_action"}
	token := issueRunToken(t, s, normal)
	if _, err := s.AuthorizeTool(context.Background(), token, "execute_action"); !errors.Is(err, apperr.ErrForbidden) {
		t.Fatal("normal run can execute")
	}
	confirmed := runScopeFixture()
	confirmed.AllowedTools = []string{"get_current_user", "get_action", "execute_action"}
	confirmed.ConfirmedActionID = uuid.NewString()
	token = issueRunToken(t, s, confirmed)
	got, err := s.AuthorizeTool(context.Background(), token, "execute_action")
	if err != nil || got.Scope.ConfirmedActionID != confirmed.ConfirmedActionID {
		t.Fatal("confirmed action scope lost", err)
	}
	if _, err := s.AuthorizeTool(context.Background(), token, "prepare_action"); !errors.Is(err, apperr.ErrForbidden) {
		t.Fatal("confirmed run can prepare another action")
	}
	for _, tools := range [][]string{{"prepare_action", "execute_action"}, {"get_action"}} {
		confirmed.AllowedTools = tools
		if _, err := s.Issue(context.Background(), confirmed); !errors.Is(err, apperr.ErrInvalidArgument) {
			t.Fatal("contradictory confirmation scope accepted", err)
		}
	}
}
