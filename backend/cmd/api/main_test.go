package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"
)

func TestRunRejectsInvalidConfigurationBeforeStartingServices(t *testing.T) {
	t.Setenv("POSTGRES_USER", "")
	err := run(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "load config") {
		t.Fatalf("got %v; expected configuration error", err)
	}
}
