package httpapi

import (
	"testing"
	"time"
)

func TestUserLimiter(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	l := newUserLimiter(1, 2) // 1 req/s, burst 2
	l.now = func() time.Time { return clock }

	for i := range 2 {
		if ok, _ := l.allow(1); !ok {
			t.Fatalf("request %d within burst denied", i)
		}
	}
	ok, wait := l.allow(1)
	if ok || wait <= 0 || retryAfterSeconds(wait) != "1" {
		t.Fatalf("third request: ok=%v wait=%v", ok, wait)
	}
	if ok, _ := l.allow(2); !ok {
		t.Fatal("other users have their own bucket")
	}
	// A denied request must not consume tokens.
	clock = clock.Add(time.Second)
	if ok, _ := l.allow(1); !ok {
		t.Fatal("token not refilled after 1s")
	}

	// Idle buckets are swept.
	l.sweepGap = 1
	clock = clock.Add(time.Hour)
	l.allow(3)
	if _, ok := l.entries[1]; ok {
		t.Fatal("idle limiter not swept")
	}
}
