//go:build integration

package main

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRunLifecycleIntegration(t *testing.T) {
	if os.Getenv("TEST_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set TEST_POSTGRES_INTEGRATION=1")
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Run("invalid agent URL", func(t *testing.T) {
		t.Setenv("AGENT_BASE_URL", "invalid")
		if err := run(logger); err == nil || !strings.Contains(err.Error(), "create agent client") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("listener error", func(t *testing.T) {
		t.Setenv("HTTP_ADDR", "invalid")
		if err := run(logger); err == nil || !strings.Contains(err.Error(), "HTTP server has failed") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("start and graceful shutdown", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := listener.Addr().String()
		_ = listener.Close()
		t.Setenv("HTTP_ADDR", addr)
		done := make(chan error, 1)
		go func() { done <- run(logger) }()
		// Сигнал посылаем только после запуска HTTP: обработчик SIGINT уже установлен.
		client := &http.Client{Timeout: 100 * time.Millisecond}
		ready := false
		for range 150 {
			select {
			case err := <-done:
				t.Fatalf("startup failed: %v", err)
			default:
			}
			response, err := client.Get("http://" + addr + "/healthz")
			if err == nil {
				_ = response.Body.Close()
				if response.StatusCode == 200 {
					ready = true
					break
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		if !ready {
			t.Fatal("HTTP server did not become ready")
		}
		process, err := os.FindProcess(os.Getpid())
		if err != nil {
			t.Fatal(err)
		}
		if err := process.Signal(os.Interrupt); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("shutdown did not finish")
		}
	})
}
