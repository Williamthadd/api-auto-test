// Package queue owns the Redis connection used for the run job queue,
// worker coordination and live-metrics pub/sub.
package queue

import (
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// NewRedis returns a client for a redis:// or rediss:// URL. Like
// database.Open it does not connect eagerly.
func NewRedis(url string) (*redis.Client, error) {
	opts, err := redis.ParseURL(url)
	if err != nil {
		// go-redis parse errors name the bad component, not the full URL.
		return nil, fmt.Errorf("parse REDIS_URL: %w", err)
	}
	if opts.DialTimeout == 0 {
		opts.DialTimeout = 5 * time.Second
	}
	return redis.NewClient(opts), nil
}
