package redis

import (
	"context"
	"fmt"
	"net"

	"github.com/ashka0x/ai-buddy/backend/internal/config"
	"github.com/redis/go-redis/v9"
)

func NewClient(ctx context.Context, cfg config.Config) (*redis.Client, error) {
	client := redis.NewClient(&redis.Options{
		Addr:                  net.JoinHostPort(cfg.RedisHost, cfg.RedisPort),
		Password:              cfg.RedisPassword,
		ContextTimeoutEnabled: true,
	})

	if err := client.Ping(ctx).Err(); err != nil {
		client.Close()
		return nil, fmt.Errorf("redis client ping: %w", err)
	}

	return client, nil
}
