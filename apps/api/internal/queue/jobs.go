package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// DefaultPrefix namespaces every key and channel.
const DefaultPrefix = "aat:"

// ControlAbort asks the worker running a run to stop it.
const ControlAbort = "abort"

// ErrTimeout is returned when a blocking wait expires.
var ErrTimeout = errors.New("queue: timed out")

// Queue is the Redis-backed job queue and event bus for runs. The runs table
// is the source of truth; the queue only carries run ids, so duplicates are
// harmless (claiming a run is atomic in MySQL).
//
//	<prefix>queue:load / :debug / :flow   lists of run public ids (LPUSH/BRPOP)
//	<prefix>run:<id>                   pub/sub: live RunEvents for the UI
//	<prefix>control:<id>               pub/sub: control commands (abort)
//	<prefix>debug:<id>                 list: the debug result (short TTL)
type Queue struct {
	rdb    *redis.Client
	prefix string
}

// NewQueue returns a queue using prefix (DefaultPrefix if empty).
func NewQueue(rdb *redis.Client, prefix string) *Queue {
	if prefix == "" {
		prefix = DefaultPrefix
	}
	return &Queue{rdb: rdb, prefix: prefix}
}

func (q *Queue) jobKey(kind domain.RunKind) string { return q.prefix + "queue:" + string(kind) }
func (q *Queue) eventsChannel(id string) string    { return q.prefix + "run:" + id }
func (q *Queue) controlChannel(id string) string   { return q.prefix + "control:" + id }
func (q *Queue) debugKey(id string) string         { return q.prefix + "debug:" + id }

// Enqueue adds a run to its kind's queue.
func (q *Queue) Enqueue(ctx context.Context, kind domain.RunKind, publicID string) error {
	if err := q.rdb.LPush(ctx, q.jobKey(kind), publicID).Err(); err != nil {
		return fmt.Errorf("enqueue run: %w", err)
	}
	return nil
}

// Dequeue blocks up to wait for the next run id of kind (FIFO).
func (q *Queue) Dequeue(ctx context.Context, kind domain.RunKind, wait time.Duration) (string, error) {
	res, err := q.rdb.BRPop(ctx, wait, q.jobKey(kind)).Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrTimeout
	}
	if err != nil {
		return "", fmt.Errorf("dequeue run: %w", err)
	}
	return res[1], nil
}

// Publish sends a live event for a run.
func (q *Queue) Publish(ctx context.Context, publicID string, ev domain.RunEvent) error {
	b, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("encode event: %w", err)
	}
	if err := q.rdb.Publish(ctx, q.eventsChannel(publicID), b).Err(); err != nil {
		return fmt.Errorf("publish event: %w", err)
	}
	return nil
}

// Subscription delivers events for one run until Close.
type Subscription struct {
	ps *redis.PubSub
	C  <-chan domain.RunEvent
}

// Close stops the subscription.
func (s *Subscription) Close() error { return s.ps.Close() }

// Subscribe listens for a run's events. The subscription is active when it
// returns, so callers can subscribe first and then read history without gaps.
func (q *Queue) Subscribe(ctx context.Context, publicID string) (*Subscription, error) {
	ps := q.rdb.Subscribe(ctx, q.eventsChannel(publicID))
	if _, err := ps.Receive(ctx); err != nil { // wait for the subscription confirmation
		_ = ps.Close()
		return nil, fmt.Errorf("subscribe: %w", err)
	}
	out := make(chan domain.RunEvent, 64)
	go func() {
		defer close(out)
		for msg := range ps.Channel() {
			var ev domain.RunEvent
			if json.Unmarshal([]byte(msg.Payload), &ev) == nil {
				out <- ev
			}
		}
	}()
	return &Subscription{ps: ps, C: out}, nil
}

// SendControl publishes a control command (e.g. ControlAbort) for a run.
func (q *Queue) SendControl(ctx context.Context, publicID, cmd string) error {
	if err := q.rdb.Publish(ctx, q.controlChannel(publicID), cmd).Err(); err != nil {
		return fmt.Errorf("send control: %w", err)
	}
	return nil
}

// Controls delivers control commands for a run until ctx ends.
func (q *Queue) Controls(ctx context.Context, publicID string) (<-chan string, error) {
	ps := q.rdb.Subscribe(ctx, q.controlChannel(publicID))
	if _, err := ps.Receive(ctx); err != nil {
		_ = ps.Close()
		return nil, fmt.Errorf("subscribe control: %w", err)
	}
	out := make(chan string, 4)
	go func() {
		defer close(out)
		defer func() { _ = ps.Close() }()
		ch := ps.Channel()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-ch:
				if !ok {
					return
				}
				select {
				case out <- msg.Payload:
				default:
				}
			}
		}
	}()
	return out, nil
}

// debugResultTTL bounds how long an unclaimed debug result is kept.
const debugResultTTL = 2 * time.Minute

// PushDebugResult stores the result of a debug send for the waiting API call.
func (q *Queue) PushDebugResult(ctx context.Context, publicID string, result []byte) error {
	key := q.debugKey(publicID)
	_, err := q.rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.RPush(ctx, key, result)
		p.Expire(ctx, key, debugResultTTL)
		return nil
	})
	if err != nil {
		return fmt.Errorf("push debug result: %w", err)
	}
	return nil
}

// WaitDebugResult blocks up to wait for a debug send's result.
func (q *Queue) WaitDebugResult(ctx context.Context, publicID string, wait time.Duration) ([]byte, error) {
	res, err := q.rdb.BLPop(ctx, wait, q.debugKey(publicID)).Result()
	if errors.Is(err, redis.Nil) {
		return nil, ErrTimeout
	}
	if err != nil {
		return nil, fmt.Errorf("wait debug result: %w", err)
	}
	return []byte(res[1]), nil
}
