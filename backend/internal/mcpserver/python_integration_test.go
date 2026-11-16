//go:build integration

package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Реальные Python SDK и HTTP/TCP. Хранилища остаются тестовыми.
// MCP_PYTHON должен указывать на Python с установленным mcp==2.3.0.
func TestPythonMCPInterop(t *testing.T) {
	python := os.Getenv("MCP_PYTHON")
	if python == "" {
		t.Skip("set MCP_PYTHON to a Python executable with mcp==2.3.0")
	}
	tokens, store, handler := newMCPFixture()
	server := httptest.NewServer(handler)
	defer server.Close()
	first := issueMCPToken(t, tokens, "u-1")
	second := issueMCPToken(t, tokens, "u-2")
	expired := issueMCPToken(t, tokens, "u-1")
	hash := sha256.Sum256([]byte(expired))
	store.mu.Lock()
	record := store.records[hash]
	record.ExpiresAt = time.Now().Add(-time.Second)
	store.records[hash] = record
	store.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "testdata/python_mcp_client.py")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	// Секреты передаются по stdin, а не через аргументы процесса или логи.
	encoder := json.NewEncoder(stdin)
	if err := encoder.Encode(map[string]any{
		"url": server.URL + "/mcp", "tokens": []string{first, second},
		"expired_token": expired,
	}); err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(stdout)
	readPhase := func(want string) {
		t.Helper()
		if !scanner.Scan() {
			// Клиент печатает безопасную диагностику без токенов и тела запроса.
			t.Fatalf("Python stopped before %s: %s", want, stderr.String())
		}
		var report struct {
			Phase     string   `json:"phase"`
			Protocols []string `json:"protocols"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &report); err != nil {
			t.Fatal("invalid Python test report")
		}
		if report.Phase != want {
			t.Fatalf("Python phase = %q, want %q", report.Phase, want)
		}
		if want == "ready" {
			t.Logf("Python negotiated protocols: %v", report.Protocols)
		}
	}
	readPhase("ready")
	if err := tokens.Revoke(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := encoder.Encode(map[string]bool{"revoked": true}); err != nil {
		t.Fatal(err)
	}
	readPhase("passed")
	if err := cmd.Wait(); err != nil {
		t.Fatalf("Python MCP check failed: %s", stderr.String())
	}
}
