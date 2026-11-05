package redis

import (
	"context"
	"errors"
	"fmt"

	goredis "github.com/redis/go-redis/v9"
)

// NewClient membuat client Redis dan memastikan server bisa dijangkau.
func NewClient(ctx context.Context, redisURL string) (*goredis.Client, error) {
	options, err := goredis.ParseURL(redisURL)
	if err != nil {
		// Error aslinya tidak dibungkus karena bisa memuat URL lengkap beserta password.
		return nil, errors.New("parse redis url: invalid format")
	}

	client := goredis.NewClient(options)
	if err := client.Ping(ctx).Err(); err != nil {
		return nil, errors.Join(fmt.Errorf("ping redis: %w", err), client.Close())
	}
	return client, nil
}
