package config

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kelseyhightower/envconfig"
)

type Config struct {
	HTTPAddr           string        `envconfig:"HTTP_ADDR"                default:":8080"`
	CORSAllowedOrigins string        `envconfig:"CORS_ALLOWED_ORIGINS"`
	ReadHeaderTimeout  time.Duration `envconfig:"HTTP_READ_HEADER_TIMEOUT" default:"5s"`
	ShutdownTimeout    time.Duration `envconfig:"SHUTDOWN_TIMEOUT"         default:"10s"`

	PostgresPort         string        `envconfig:"POSTGRES_PORT"          default:"5432"`
	PostgresHost         string        `envconfig:"POSTGRES_HOST"          default:"localhost"`
	PostgresUser         string        `envconfig:"POSTGRES_USER"          required:"true"`
	PostgresPassword     string        `envconfig:"POSTGRES_PASSWORD"      required:"true"`
	PostgresDatabase     string        `envconfig:"POSTGRES_DB"            required:"true"`
	PostgresQueryTimeout time.Duration `envconfig:"POSTGRES_QUERY_TIMEOUT" default:"3s"`

	RedisHost         string        `envconfig:"REDIS_HOST"          default:"localhost"`
	RedisPort         string        `envconfig:"REDIS_PORT"          default:"6379"`
	RedisPassword     string        `envconfig:"REDIS_PASSWORD"      required:"true"`
	RedisQueryTimeout time.Duration `envconfig:"REDIS_QUERY_TIMEOUT" default:"3s"`

	SessionTTL time.Duration `envconfig:"SESSION_TTL" default:"12h"`

	AgentBaseURL      string        `envconfig:"AGENT_BASE_URL" default:"http://localhost:8000"`
	AgentServiceToken string        `envconfig:"AGENT_SERVICE_TOKEN" required:"true"`
	AgentHTTPTimeout  time.Duration `envconfig:"AGENT_HTTP_TIMEOUT" default:"130s"`
}

// Load читает окружение и проверяет ограничения, которые не проверяет envconfig.
func Load() (Config, error) {
	var cfg Config
	if err := envconfig.Process("", &cfg); err != nil {
		return Config{}, fmt.Errorf("read configuration: %w", err)
	}
	for _, setting := range []struct {
		name  string
		value string
	}{
		{"HTTP_ADDR", cfg.HTTPAddr},
		{"POSTGRES_HOST", cfg.PostgresHost},
		{"POSTGRES_PORT", cfg.PostgresPort},
		{"POSTGRES_USER", cfg.PostgresUser},
		{"POSTGRES_PASSWORD", cfg.PostgresPassword},
		{"POSTGRES_DB", cfg.PostgresDatabase},
		{"REDIS_HOST", cfg.RedisHost},
		{"REDIS_PORT", cfg.RedisPort},
		{"REDIS_PASSWORD", cfg.RedisPassword},
		{"AGENT_BASE_URL", cfg.AgentBaseURL},
		{"AGENT_SERVICE_TOKEN", cfg.AgentServiceToken},
	} {
		if strings.TrimSpace(setting.value) == "" {
			return Config{}, fmt.Errorf("%s: %w", setting.name, errors.New("value must not be empty"))
		}
	}
	if cfg.ReadHeaderTimeout <= 0 {
		return Config{}, fmt.Errorf("HTTP_READ_HEADER_TIMEOUT: %w", errors.New("duration must be positive"))
	}
	if cfg.ShutdownTimeout <= 0 {
		return Config{}, fmt.Errorf("SHUTDOWN_TIMEOUT: %w", errors.New("duration must be positive"))
	}
	if cfg.PostgresQueryTimeout <= 0 {
		return Config{}, fmt.Errorf("POSTGRES_QUERY_TIMEOUT: %w", errors.New("duration must be positive"))
	}
	if cfg.RedisQueryTimeout <= 0 {
		return Config{}, fmt.Errorf("REDIS_QUERY_TIMEOUT: %w", errors.New("duration must be positive"))
	}
	if cfg.AgentHTTPTimeout <= 0 {
		return Config{}, fmt.Errorf(
			"AGENT_HTTP_TIMEOUT: %w",
			errors.New("duration must be positive"),
		)
	}
	if cfg.SessionTTL < time.Millisecond {
		return Config{}, fmt.Errorf(
			"SESSION_TTL: %w",
			errors.New("duration must be at least 1ms"),
		)
	}
	return cfg, nil
}
