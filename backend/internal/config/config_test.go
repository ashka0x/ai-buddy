package config

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	for _, name := range []string{"HTTP_ADDR", "CORS_ALLOWED_ORIGINS", "HTTP_READ_HEADER_TIMEOUT", "SHUTDOWN_TIMEOUT"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}

	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := Config{HTTPAddr: ":8080", ReadHeaderTimeout: 5 * time.Second, ShutdownTimeout: 10 * time.Second}
	if got != want {
		t.Fatalf("Load() = %+v, want %+v", got, want)
	}
}

func TestLoadEnvironment(t *testing.T) {
	t.Setenv("HTTP_ADDR", "127.0.0.1:9000")
	t.Setenv("CORS_ALLOWED_ORIGINS", "http://localhost:5173")
	t.Setenv("HTTP_READ_HEADER_TIMEOUT", "250ms")
	t.Setenv("SHUTDOWN_TIMEOUT", "1m")

	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := Config{HTTPAddr: "127.0.0.1:9000", CORSAllowedOrigins: "http://localhost:5173", ReadHeaderTimeout: 250 * time.Millisecond, ShutdownTimeout: time.Minute}
	if got != want {
		t.Fatalf("Load() = %+v, want %+v", got, want)
	}
}

func TestLoadInvalidEnvironment(t *testing.T) {
	for _, name := range []string{"HTTP_ADDR", "HTTP_READ_HEADER_TIMEOUT", "SHUTDOWN_TIMEOUT"} {
		values := []string{"", " "}
		if name != "HTTP_ADDR" {
			values = append(values, "invalid", "0s", "-1s", "999999999999999999999h")
		}
		for _, value := range values {
			t.Run(name+"/"+value, func(t *testing.T) {
				t.Setenv("HTTP_ADDR", ":8080")
				t.Setenv("HTTP_READ_HEADER_TIMEOUT", "5s")
				t.Setenv("SHUTDOWN_TIMEOUT", "10s")
				t.Setenv(name, value)

				_, err := Load()
				if err == nil {
					t.Fatal("expected an error")
				}
				if !strings.Contains(err.Error(), name) {
					t.Fatalf("error %q does not name %s", err, name)
				}
				if errors.Unwrap(err) == nil {
					t.Fatalf("error %q does not wrap a cause", err)
				}
			})
		}
	}
}
