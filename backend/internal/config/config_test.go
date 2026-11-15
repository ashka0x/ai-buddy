package config

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// Изолируем тесты от окружения
func prepareEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"HTTP_ADDR", "CORS_ALLOWED_ORIGINS", "HTTP_READ_HEADER_TIMEOUT", "SHUTDOWN_TIMEOUT",
		"POSTGRES_HOST", "POSTGRES_PORT", "POSTGRES_USER", "POSTGRES_PASSWORD",
		"POSTGRES_DB", "POSTGRES_QUERY_TIMEOUT",
		"REDIS_HOST", "REDIS_PORT", "REDIS_PASSWORD", "REDIS_QUERY_TIMEOUT",
		"SESSION_TTL",
	} {
		unsetEnvironment(t, name)
	}
	t.Setenv("POSTGRES_USER", "test_user")
	t.Setenv("POSTGRES_PASSWORD", "test-postgres-password")
	t.Setenv("POSTGRES_DB", "test_ai_buddy")
	t.Setenv("REDIS_PASSWORD", "test-redis-password")
}

func unsetEnvironment(t *testing.T, name string) {
	t.Helper()
	// Setenv регистрирует восстановление исходного значения через t.Cleanup.
	t.Setenv(name, "")
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
}

func TestLoadDefaults(t *testing.T) {
	prepareEnvironment(t)
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		HTTPAddr: ":8080", ReadHeaderTimeout: 5 * time.Second, ShutdownTimeout: 10 * time.Second,
		PostgresHost: "localhost", PostgresPort: "5432", PostgresUser: "test_user",
		PostgresPassword: "test-postgres-password", PostgresDatabase: "test_ai_buddy",
		PostgresQueryTimeout: 3 * time.Second,
		RedisHost:            "localhost", RedisPort: "6379", RedisPassword: "test-redis-password",
		RedisQueryTimeout: 3 * time.Second,
		SessionTTL:        12 * time.Hour,
	}
	if got != want {
		t.Fatal("Load() does not match expected defaults and required settings")
	}
}

func TestLoadEnvironment(t *testing.T) {
	prepareEnvironment(t)
	for name, value := range map[string]string{
		"HTTP_ADDR": "127.0.0.1:9000", "CORS_ALLOWED_ORIGINS": "http://localhost:5173,http://localhost:3000",
		"HTTP_READ_HEADER_TIMEOUT": "250ms", "SHUTDOWN_TIMEOUT": "1m",
		"POSTGRES_HOST": "postgres", "POSTGRES_PORT": "5433", "POSTGRES_USER": "test_user",
		"POSTGRES_PASSWORD": "another-test-postgres-password", "POSTGRES_DB": "another_test_db",
		"POSTGRES_QUERY_TIMEOUT": "1500ms", "REDIS_HOST": "redis", "REDIS_PORT": "6380",
		"REDIS_PASSWORD": "another-test-redis-password", "REDIS_QUERY_TIMEOUT": "750ms",
		"SESSION_TTL": "2h",
	} {
		t.Setenv(name, value)
	}
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		HTTPAddr: "127.0.0.1:9000", CORSAllowedOrigins: "http://localhost:5173,http://localhost:3000",
		ReadHeaderTimeout: 250 * time.Millisecond, ShutdownTimeout: time.Minute,
		PostgresHost: "postgres", PostgresPort: "5433", PostgresUser: "test_user",
		PostgresPassword: "another-test-postgres-password", PostgresDatabase: "another_test_db",
		PostgresQueryTimeout: 1500 * time.Millisecond,
		RedisHost:            "redis", RedisPort: "6380", RedisPassword: "another-test-redis-password",
		RedisQueryTimeout: 750 * time.Millisecond,
		SessionTTL:        2 * time.Hour,
	}
	if got != want {
		t.Fatal("Load() does not match explicit environment settings")
	}
}

func TestLoadInvalidEnvironment(t *testing.T) {
	for _, name := range []string{
		"HTTP_ADDR", "HTTP_READ_HEADER_TIMEOUT", "SHUTDOWN_TIMEOUT",
		"POSTGRES_QUERY_TIMEOUT", "REDIS_QUERY_TIMEOUT",
		"SESSION_TTL",
	} {
		values := []string{"", " "}
		if name != "HTTP_ADDR" {
			values = append(values, "invalid", "0s", "-1s", "999999999999999999999h")
		}
		if name == "SESSION_TTL" {
			values = append(values, "1ns", "999us")
		}
		for _, value := range values {
			t.Run(name+"/"+value, func(t *testing.T) {
				prepareEnvironment(t)
				t.Setenv(name, value)
				assertLoadError(t, name)
			})
		}
	}
}

func TestLoadMinimumSessionTTL(t *testing.T) {
	prepareEnvironment(t)
	t.Setenv("SESSION_TTL", "1ms")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SessionTTL != time.Millisecond {
		t.Fatal("expected minimum session TTL of 1ms")
	}
}

func TestLoadMissingRequiredEnvironment(t *testing.T) {
	for _, name := range []string{"POSTGRES_USER", "POSTGRES_PASSWORD", "POSTGRES_DB", "REDIS_PASSWORD"} {
		t.Run(name, func(t *testing.T) {
			prepareEnvironment(t)
			unsetEnvironment(t, name)
			assertLoadError(t, name)
		})
	}
}

func TestLoadBlankRequiredStrings(t *testing.T) {
	for _, name := range []string{
		"HTTP_ADDR", "POSTGRES_HOST", "POSTGRES_PORT", "POSTGRES_USER",
		"POSTGRES_PASSWORD", "POSTGRES_DB", "REDIS_HOST", "REDIS_PORT", "REDIS_PASSWORD",
	} {
		for _, value := range []string{"", " ", "\t\n"} {
			t.Run(name+"/"+value, func(t *testing.T) {
				prepareEnvironment(t)
				t.Setenv(name, value)
				assertLoadError(t, name)
			})
		}
	}
}

func TestLoadPreservesPasswordWhitespace(t *testing.T) {
	prepareEnvironment(t)
	const password = " test password "
	t.Setenv("POSTGRES_PASSWORD", password)
	t.Setenv("REDIS_PASSWORD", password)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PostgresPassword != password || cfg.RedisPassword != password {
		t.Fatal("Load() must preserve nonblank passwords exactly")
	}
}

func assertLoadError(t *testing.T, name string) {
	t.Helper()
	got, err := Load()
	if err == nil {
		t.Fatal("expected an error")
	}
	if got != (Config{}) {
		t.Fatal("Load() must return Config{} on error")
	}
	if !strings.Contains(err.Error(), name) {
		t.Fatalf("error does not name %s", name)
	}
	if errors.Unwrap(err) == nil {
		t.Fatal("configuration error does not wrap its cause")
	}
}
