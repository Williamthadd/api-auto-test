package queue

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// DefaultWorkersKey is the sorted set holding worker heartbeats
// (member = worker id, score = last heartbeat in unix milliseconds).
const DefaultWorkersKey = "aat:workers"

// WorkerRegistry tracks live workers through heartbeats so the API can report
// whether anything is available to execute runs.
type WorkerRegistry struct {
	rdb redis.Cmdable
	key string
	now func() time.Time
}

// NewWorkerRegistry returns a registry stored under key (DefaultWorkersKey if empty).
func NewWorkerRegistry(rdb redis.Cmdable, key string) *WorkerRegistry {
	if key == "" {
		key = DefaultWorkersKey
	}
	return &WorkerRegistry{rdb: rdb, key: key, now: time.Now}
}

// Heartbeat records that worker id is alive and prunes entries older than
// staleAfter so the set cannot grow without bound.
func (r *WorkerRegistry) Heartbeat(ctx context.Context, id string, staleAfter time.Duration) error {
	now := r.now()
	cutoff := now.Add(-staleAfter).UnixMilli()
	_, err := r.rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.ZAdd(ctx, r.key, redis.Z{Score: float64(now.UnixMilli()), Member: id})
		p.ZRemRangeByScore(ctx, r.key, "-inf", "("+strconv.FormatInt(cutoff, 10))
		return nil
	})
	if err != nil {
		return fmt.Errorf("worker heartbeat: %w", err)
	}
	return nil
}

// ActiveCount returns the number of workers that sent a heartbeat within the
// last window.
func (r *WorkerRegistry) ActiveCount(ctx context.Context, window time.Duration) (int64, error) {
	minScore := strconv.FormatInt(r.now().Add(-window).UnixMilli(), 10)
	n, err := r.rdb.ZCount(ctx, r.key, minScore, "+inf").Result()
	if err != nil {
		return 0, fmt.Errorf("count active workers: %w", err)
	}
	return n, nil
}

// Remove deregisters a worker, typically on graceful shutdown.
func (r *WorkerRegistry) Remove(ctx context.Context, id string) error {
	if err := r.rdb.ZRem(ctx, r.key, id).Err(); err != nil {
		return fmt.Errorf("remove worker: %w", err)
	}
	return nil
}
