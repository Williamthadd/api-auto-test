package httpapi

import (
	"math"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// userLimiter is an in-memory token bucket per user. It protects a single API
// instance; a shared (Redis) limiter is needed once the API is scaled out.
type userLimiter struct {
	mu       sync.Mutex
	rps      rate.Limit
	burst    int
	entries  map[uint64]*limiterEntry
	calls    int
	now      func() time.Time
	idleTTL  time.Duration
	sweepGap int
}

type limiterEntry struct {
	lim  *rate.Limiter
	seen time.Time
}

func newUserLimiter(rps float64, burst int) *userLimiter {
	return &userLimiter{
		rps: rate.Limit(rps), burst: burst, entries: map[uint64]*limiterEntry{},
		now: time.Now, idleTTL: 10 * time.Minute, sweepGap: 1000,
	}
}

// allow reports whether user may make a request now, and if not, how long to wait.
func (u *userLimiter) allow(user uint64) (bool, time.Duration) {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := u.now()
	u.calls++
	if u.calls%u.sweepGap == 0 {
		for id, e := range u.entries {
			if now.Sub(e.seen) > u.idleTTL {
				delete(u.entries, id)
			}
		}
	}
	e, ok := u.entries[user]
	if !ok {
		e = &limiterEntry{lim: rate.NewLimiter(u.rps, u.burst)}
		u.entries[user] = e
	}
	e.seen = now
	r := e.lim.ReserveN(now, 1)
	if delay := r.DelayFrom(now); delay > 0 {
		r.CancelAt(now)
		return false, delay
	}
	return true, 0
}

// retryAfterSeconds rounds the wait up to whole seconds (minimum 1).
func retryAfterSeconds(d time.Duration) string {
	return strconv.Itoa(max(1, int(math.Ceil(d.Seconds()))))
}
