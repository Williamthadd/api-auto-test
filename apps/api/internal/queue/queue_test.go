package queue

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/testutil"
)

func TestNewRedis(t *testing.T) {
	tests := []struct {
		name     string
		url      string
		wantErr  bool
		wantAddr string
		wantDB   int
	}{
		{name: "plain", url: "redis://127.0.0.1:6379/0", wantAddr: "127.0.0.1:6379"},
		{name: "db number", url: "redis://cache:6380/15", wantAddr: "cache:6380", wantDB: 15},
		{name: "bad scheme", url: "http://cache:6379", wantErr: true},
		{name: "bad db", url: "redis://cache:6379/notanumber", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := NewRedis(tt.url)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			if c.Options().Addr != tt.wantAddr || c.Options().DB != tt.wantDB {
				t.Errorf("addr/db = %s/%d", c.Options().Addr, c.Options().DB)
			}
		})
	}
}

func TestWorkerRegistryIntegration(t *testing.T) {
	rdb := testutil.Redis(t)
	ctx := context.Background()
	key := "aat:test:workers:" + testutil.RandomSuffix(t)
	t.Cleanup(func() { _ = rdb.Del(context.Background(), key).Err() })

	reg := NewWorkerRegistry(rdb, key)
	clock := time.Now()
	reg.now = func() time.Time { return clock }

	if n, err := reg.ActiveCount(ctx, 15*time.Second); err != nil || n != 0 {
		t.Fatalf("empty registry: n=%d err=%v", n, err)
	}

	if err := reg.Heartbeat(ctx, "w-old", time.Minute); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(20 * time.Second)
	if err := reg.Heartbeat(ctx, "w-new", time.Minute); err != nil {
		t.Fatal(err)
	}

	// w-old is outside the 15s window but not yet pruned.
	if n, err := reg.ActiveCount(ctx, 15*time.Second); err != nil || n != 1 {
		t.Fatalf("active within 15s: n=%d err=%v, want 1", n, err)
	}
	if total := rdb.ZCard(ctx, key).Val(); total != 2 {
		t.Fatalf("set size = %d, want 2 before pruning", total)
	}

	// A heartbeat with a short stale window prunes w-old.
	if err := reg.Heartbeat(ctx, "w-new", 10*time.Second); err != nil {
		t.Fatal(err)
	}
	members := rdb.ZRange(ctx, key, 0, -1).Val()
	if strings.Join(members, ",") != "w-new" {
		t.Fatalf("members after prune = %v, want [w-new]", members)
	}

	if err := reg.Remove(ctx, "w-new"); err != nil {
		t.Fatal(err)
	}
	if n, _ := reg.ActiveCount(ctx, time.Hour); n != 0 {
		t.Fatalf("after Remove: n=%d, want 0", n)
	}
}
