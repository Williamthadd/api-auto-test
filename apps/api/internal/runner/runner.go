// Package runner executes a prepared k6 run directory. Runner is the seam
// for future isolation backends (Docker, Kubernetes Jobs); Local spawns the
// k6 binary as a child process.
package runner

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/k6out"
)

// Spec describes one k6 invocation.
type Spec struct {
	Dir     string   // run directory (cwd of k6); contains main.js, config.json, ...
	Args    []string // k6 arguments (runplan.Plan.Args)
	Env     []string // complete environment (runplan.Plan.Env)
	Timeout time.Duration
	// MetricsFile, when set, is tailed (relative to Dir) and every point is
	// passed to OnPoint while the run progresses.
	MetricsFile string
	OnPoint     func(k6out.Point)
	// ConsoleFile, when set, is tailed too: every line of console output is passed
	// to OnConsole as it is written. Lines are only valid during the call.
	ConsoleFile string
	OnConsole   func(line []byte)
}

// Result is the outcome of a run.
type Result struct {
	ExitCode int
	Aborted  bool // the caller cancelled ctx
	TimedOut bool // Spec.Timeout elapsed
	Stderr   string
	Duration time.Duration
}

// Runner executes runs.
type Runner interface {
	Run(ctx context.Context, spec Spec) (Result, error)
}

// Local runs k6 as a child process of the worker.
type Local struct {
	Binary string        // path to the k6 binary
	Grace  time.Duration // SIGINT → SIGKILL delay (default 15s)
}

// stderrCap bounds captured stderr (the tail is kept).
const stderrCap = 64 << 10

type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > stderrCap {
		t.buf = t.buf[len(t.buf)-stderrCap:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// Run starts k6 and waits for it. Cancelling ctx aborts the run gracefully:
// SIGINT lets k6 stop VUs and still write its summary, SIGKILL follows after
// Grace. The process gets its own process group so the whole tree is signalled.
func (l *Local) Run(ctx context.Context, spec Spec) (Result, error) {
	grace := l.Grace
	if grace <= 0 {
		grace = 15 * time.Second
	}
	cmd := exec.Command(l.Binary, spec.Args...) //nolint:gosec,noctx // binary from config; lifetime managed below
	cmd.Dir = spec.Dir
	cmd.Env = spec.Env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stderr := &tailBuffer{}
	cmd.Stdout = stderr // stdout is quiet (--quiet, handleSummary); keep anything unexpected
	cmd.Stderr = stderr

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("start k6: %w", err)
	}
	exited := make(chan struct{})
	waitErr := make(chan error, 1)
	go func() {
		waitErr <- cmd.Wait()
		close(exited)
	}()

	tail := func(file string, every time.Duration, fn func([]byte)) <-chan error {
		done := make(chan error, 1)
		if file == "" || fn == nil {
			done <- nil
			return done
		}
		go func() {
			done <- k6out.Tail(context.WithoutCancel(ctx), filepath.Join(spec.Dir, file), exited, every, fn)
		}()
		return done
	}
	var onMetric func([]byte)
	if spec.OnPoint != nil {
		onMetric = func(line []byte) {
			if p, ok := k6out.ParseLine(line); ok {
				spec.OnPoint(p)
			}
		}
	}
	metricsDone := tail(spec.MetricsFile, 250*time.Millisecond, onMetric)
	consoleDone := tail(spec.ConsoleFile, 100*time.Millisecond, spec.OnConsole)

	var res Result
	timeout := spec.Timeout
	if timeout <= 0 {
		timeout = 24 * time.Hour
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	stop := func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
		select {
		case <-exited:
		case <-time.After(grace):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}
	select {
	case <-exited:
	case <-ctx.Done():
		res.Aborted = true
		stop()
	case <-timer.C:
		res.TimedOut = true
		stop()
	}
	err := <-waitErr
	metricsErr, consoleErr := <-metricsDone, <-consoleDone
	if metricsErr != nil {
		return res, fmt.Errorf("read k6 metrics: %w", metricsErr)
	}
	if consoleErr != nil {
		return res, fmt.Errorf("read k6 console output: %w", consoleErr)
	}
	res.Duration = time.Since(start)
	res.Stderr = stderr.String()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		res.ExitCode = 0
	case errors.As(err, &exitErr):
		res.ExitCode = exitErr.ExitCode() // -1 when killed by a signal
	default:
		return res, fmt.Errorf("wait for k6: %w", err)
	}
	return res, nil
}
