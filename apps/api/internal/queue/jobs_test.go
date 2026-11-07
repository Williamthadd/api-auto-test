package queue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/testutil"
)

func TestQueueIntegration(t *testing.T) {
	rdb := testutil.Redis(t)
	ctx := context.Background()
	prefix := "aat:test:" + testutil.RandomSuffix(t) + ":"
	q := NewQueue(rdb, prefix)
	t.Cleanup(func() {
		keys, _ := rdb.Keys(context.Background(), prefix+"*").Result()
		if len(keys) > 0 {
			_ = rdb.Del(context.Background(), keys...).Err()
		}
	})

	t.Run("FIFO per kind", func(t *testing.T) {
		for _, id := range []string{"a", "b"} {
			if err := q.Enqueue(ctx, domain.RunKindLoad, id); err != nil {
				t.Fatal(err)
			}
		}
		_ = q.Enqueue(ctx, domain.RunKindDebug, "d")
		for _, want := range []string{"a", "b"} {
			got, err := q.Dequeue(ctx, domain.RunKindLoad, time.Second)
			if err != nil || got != want {
				t.Fatalf("Dequeue = %q, %v; want %q", got, err, want)
			}
		}
		if _, err := q.Dequeue(ctx, domain.RunKindLoad, 100*time.Millisecond); !errors.Is(err, ErrTimeout) {
			t.Fatalf("empty queue: %v", err)
		}
		if got, _ := q.Dequeue(ctx, domain.RunKindDebug, time.Second); got != "d" {
			t.Fatalf("debug queue = %q", got)
		}
	})

	t.Run("events", func(t *testing.T) {
		sub, err := q.Subscribe(ctx, "run1")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = sub.Close() }()
		if err := q.Publish(ctx, "run1", domain.RunEvent{Type: "metrics", Samples: []domain.MetricSample{{T: 3, Requests: 7}}}); err != nil {
			t.Fatal(err)
		}
		_ = q.Publish(ctx, "other", domain.RunEvent{Type: "metrics"})
		select {
		case ev := <-sub.C:
			if ev.Type != "metrics" || len(ev.Samples) != 1 || ev.Samples[0].Requests != 7 {
				t.Fatalf("event = %+v", ev)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no event")
		}
	})

	t.Run("control", func(t *testing.T) {
		cctx, cancel := context.WithCancel(ctx)
		defer cancel()
		ch, err := q.Controls(cctx, "run2")
		if err != nil {
			t.Fatal(err)
		}
		_ = q.SendControl(ctx, "run2", ControlAbort)
		select {
		case cmd := <-ch:
			if cmd != ControlAbort {
				t.Fatalf("cmd = %q", cmd)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no control message")
		}
	})

	t.Run("debug results", func(t *testing.T) {
		if _, err := q.WaitDebugResult(ctx, "run3", 100*time.Millisecond); !errors.Is(err, ErrTimeout) {
			t.Fatalf("no result yet: %v", err)
		}
		if err := q.PushDebugResult(ctx, "run3", []byte(`{"ok":true}`)); err != nil {
			t.Fatal(err)
		}
		if ttl := rdb.TTL(ctx, prefix+"debug:run3").Val(); ttl <= 0 {
			t.Errorf("debug result has no TTL: %v", ttl)
		}
		got, err := q.WaitDebugResult(ctx, "run3", time.Second)
		if err != nil || string(got) != `{"ok":true}` {
			t.Fatalf("result = %s, %v", got, err)
		}
	})
}
