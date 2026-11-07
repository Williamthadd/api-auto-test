package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/williamthadd/api-auto-test/apps/api/internal/version"
)

// Health statuses.
const (
	StatusOK          = "ok"
	StatusDegraded    = "degraded"
	StatusUnavailable = "unavailable"
)

const checkTimeout = 2 * time.Second

// Checker is a named dependency probe (MySQL ping, Redis ping, ...).
type Checker struct {
	Name  string
	Check func(ctx context.Context) error
}

// WorkerCounter reports how many workers sent a heartbeat recently.
type WorkerCounter interface {
	ActiveCount(ctx context.Context, window time.Duration) (int64, error)
}

// CheckResult is the outcome of one Checker. Failure details are logged, not
// returned, so connection errors never leak hostnames or credentials.
type CheckResult struct {
	Name      string `json:"name"`
	Status    string `json:"status"`
	LatencyMs int64  `json:"latencyMs"`
}

// WorkersInfo summarizes worker availability.
type WorkersInfo struct {
	Status string `json:"status"`
	Active int64  `json:"active"`
}

// HealthResponse is returned by GET /api/v1/health.
type HealthResponse struct {
	Status  string        `json:"status"`
	Env     string        `json:"env"`
	Version version.Info  `json:"version"`
	Time    time.Time     `json:"time"`
	Checks  []CheckResult `json:"checks"`
	Workers *WorkersInfo  `json:"workers,omitempty"`
}

type healthHandler struct {
	logger       *slog.Logger
	env          string
	checkers     []Checker
	workers      WorkerCounter
	workerWindow time.Duration
}

// runChecks probes every dependency concurrently with a per-check timeout.
// Results keep the order of h.checkers.
func (h *healthHandler) runChecks(ctx context.Context) ([]CheckResult, bool) {
	results := make([]CheckResult, len(h.checkers))
	var wg sync.WaitGroup
	for i, chk := range h.checkers {
		wg.Go(func() {
			cctx, cancel := context.WithTimeout(ctx, checkTimeout)
			defer cancel()
			start := time.Now()
			err := chk.Check(cctx)
			res := CheckResult{Name: chk.Name, Status: StatusOK, LatencyMs: time.Since(start).Milliseconds()}
			if err != nil {
				res.Status = StatusUnavailable
				h.logger.WarnContext(ctx, "health check failed", "check", chk.Name, "error", err)
			}
			results[i] = res
		})
	}
	wg.Wait()

	healthy := true
	for _, r := range results {
		if r.Status != StatusOK {
			healthy = false
		}
	}
	return results, healthy
}

// liveness: the process is up and serving HTTP. Never touches dependencies.
func (h *healthHandler) liveness(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": StatusOK})
}

// readiness: 200 only when every dependency answers; 503 otherwise.
func (h *healthHandler) readiness(c *gin.Context) {
	results, healthy := h.runChecks(c.Request.Context())
	status, code := StatusOK, http.StatusOK
	if !healthy {
		status, code = StatusUnavailable, http.StatusServiceUnavailable
	}
	c.JSON(code, gin.H{"status": status, "checks": results})
}

// details: full status for the web UI. Always 200 so the UI can render a
// degraded state; probes should use /readyz.
func (h *healthHandler) details(c *gin.Context) {
	ctx := c.Request.Context()
	results, healthy := h.runChecks(ctx)
	resp := HealthResponse{
		Status:  StatusOK,
		Env:     h.env,
		Version: version.Get(),
		Time:    time.Now().UTC(),
		Checks:  results,
	}
	if !healthy {
		resp.Status = StatusDegraded
	}
	if h.workers != nil {
		cctx, cancel := context.WithTimeout(ctx, checkTimeout)
		defer cancel()
		n, err := h.workers.ActiveCount(cctx, h.workerWindow)
		info := &WorkersInfo{Status: StatusOK, Active: n}
		switch {
		case err != nil:
			info.Status = StatusUnavailable
			h.logger.WarnContext(ctx, "worker count failed", "error", err)
		case n == 0:
			// No worker means runs will queue but never execute.
			info.Status = StatusUnavailable
		}
		resp.Workers = info
	}
	c.JSON(http.StatusOK, resp)
}
