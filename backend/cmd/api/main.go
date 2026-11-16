package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/agentclient"
	"github.com/ashka0x/ai-buddy/backend/internal/config"
	"github.com/ashka0x/ai-buddy/backend/internal/corporate"
	"github.com/ashka0x/ai-buddy/backend/internal/features/actions"
	"github.com/ashka0x/ai-buddy/backend/internal/features/auth"
	"github.com/ashka0x/ai-buddy/backend/internal/features/chat"
	"github.com/ashka0x/ai-buddy/backend/internal/httpapi"
	"github.com/ashka0x/ai-buddy/backend/internal/mcpserver"
	"github.com/ashka0x/ai-buddy/backend/internal/middleware"
	"github.com/ashka0x/ai-buddy/backend/internal/storage/postgres"
	"github.com/ashka0x/ai-buddy/backend/internal/storage/redis"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("application stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	poolInitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	postgresPool, err := postgres.NewPool(poolInitCtx, cfg)
	cancel()
	if err != nil {
		return fmt.Errorf("failed to init postgres connection pool: %w", err)
	}
	defer postgresPool.Close()

	logger.Info("postgres connection pool initialized",
		"host", cfg.PostgresHost,
		"port", cfg.PostgresPort,
		"database", cfg.PostgresDatabase,
	)

	redisClientInitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	redisClient, err := redis.NewClient(redisClientInitCtx, cfg)
	cancel()
	if err != nil {
		return fmt.Errorf("failed to init redis client: %w", err)
	}
	defer redisClient.Close()

	logger.Info("redis client initialized",
		"host", cfg.RedisHost,
		"port", cfg.RedisPort,
	)

	accountRepo := postgres.NewAccountRepository(
		postgresPool,
		cfg.PostgresQueryTimeout,
	)
	sessionRepo := redis.NewSessionRepository(
		redisClient,
		cfg.RedisQueryTimeout,
	)
	authService, err := auth.NewService(accountRepo, sessionRepo, cfg.SessionTTL)
	if err != nil {
		return fmt.Errorf("create auth service: %w", err)
	}

	runTokenRepo := redis.NewRunTokenRepository(redisClient, cfg.RedisQueryTimeout)
	runTokenService := auth.NewRunTokenService(runTokenRepo)

	conversationRepo := postgres.NewConversationRepository(
		postgresPool,
		cfg.PostgresQueryTimeout,
	)

	agentClient, err := agentclient.New(
		cfg.AgentBaseURL,
		cfg.AgentServiceToken,
		cfg.AgentHTTPTimeout,
	)
	if err != nil {
		return fmt.Errorf("create agent client: %w", err)
	}

	actionService := actions.NewService(postgres.NewActionRepository(postgresPool, cfg.PostgresQueryTimeout), corporate.NewLeaveMock(postgresPool, cfg.PostgresQueryTimeout), cfg.PostgresQueryTimeout)
	chatService, err := chat.NewService(
		conversationRepo,
		agentClient,
		runTokenService,
		cfg.AgentHTTPTimeout,
		max(cfg.PostgresQueryTimeout, cfg.RedisQueryTimeout),
		actionService,
	)
	if err != nil {
		return fmt.Errorf("create chat service: %w", err)
	}

	mcpHandler := mcpserver.NewHandler(runTokenService, accountRepo, actionService)

	var handler http.Handler = httpapi.NewRouter(authService, chatService, mcpHandler, actionService)
	handler = middleware.CORS(strings.Split(cfg.CORSAllowedOrigins, ","))(handler)
	handler = middleware.Recover(handler)
	handler = middleware.Logging(handler)
	handler = middleware.RequestID(logger)(handler)

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("starting server", "addr", server.Addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return fmt.Errorf("the HTTP server has failed: %w", err)
	case <-ctx.Done():
		logger.Info("shutting down...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()

		if err := server.Shutdown(shutdownCtx); err != nil {
			if closeErr := server.Close(); closeErr != nil {
				logger.Error("force close HTTP server", "error", closeErr)
			}
			return fmt.Errorf("shutdown HTTP server: %w", err)
		}

		logger.Info("HTTP server stopped gracefully")
	}

	return nil
}
