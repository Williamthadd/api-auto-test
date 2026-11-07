package runner

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/k6out"
)

// fakeK6 writes a shell script standing in for k6 so the process handling is
// tested without the real binary.
func fakeK6(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fake-k6")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil { //nolint:gosec // test helper must be executable
		t.Fatal(err)
	}
	return p
}

const point = `{"metric":"http_reqs","type":"Point","data":{"time":"2026-01-01T00:00:00Z","value":1,"tags":{"status":"200"}}}`

func TestLocalRunExitCodesAndMetrics(t *testing.T) {
	tests := []struct {
		name     string
		script   string
		wantCode int
		points   int64
	}{
		{"success with metrics", `echo '` + point + `' >> metrics.json; echo '` + point + `' >> metrics.json; exit 0`, 0, 2},
		{"thresholds crossed", `echo '{"level":"error","msg":"thresholds crossed"}' >&2; exit 99`, 99, 0},
		{"script error", `exit 107`, 107, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var n atomic.Int64
			l := &Local{Binary: fakeK6(t, tt.script)}
			res, err := l.Run(context.Background(), Spec{
				Dir: t.TempDir(), Env: []string{"A=1"}, Timeout: 10 * time.Second,
				MetricsFile: "metrics.json", OnPoint: func(k6out.Point) { n.Add(1) },
			})
			if err != nil {
				t.Fatal(err)
			}
			if res.ExitCode != tt.wantCode || res.Aborted || res.TimedOut || n.Load() != tt.points {
				t.Fatalf("result = %+v, points = %d", res, n.Load())
			}
			if tt.wantCode == 99 && res.Stderr == "" {
				t.Error("stderr not captured")
			}
		})
	}
}

func TestLocalRunEnvIsExactlyTheSpec(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WORKER_ONLY_SECRET", "must-not-leak")
	l := &Local{Binary: fakeK6(t, `env > env.txt`)}
	if _, err := l.Run(context.Background(), Spec{Dir: dir, Env: []string{"AAT_SECRET_V0=x"}, Timeout: 5 * time.Second}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "env.txt"))
	if got := string(b); contains(got, "WORKER_ONLY_SECRET") || !contains(got, "AAT_SECRET_V0=x") {
		t.Fatalf("child env = %q", got)
	}
}

func TestLocalRunAbortAndTimeout(t *testing.T) {
	// Traps SIGINT like k6 (graceful stop) and exits 105.
	graceful := `trap 'echo stopped > stopped.txt; exit 105' INT; touch ready.txt; while true; do sleep 0.05; done`
	stubborn := `trap '' INT; while true; do sleep 0.05; done` // ignores SIGINT → SIGKILL

	t.Run("abort is graceful", func(t *testing.T) {
		dir := t.TempDir()
		ctx, cancel := context.WithCancel(context.Background())
		go func() { // abort once the trap is installed (start-up is slow under -race)
			for {
				if _, err := os.Stat(filepath.Join(dir, "ready.txt")); err == nil {
					cancel()
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
		res, err := (&Local{Binary: fakeK6(t, graceful)}).Run(ctx, Spec{Dir: dir, Timeout: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Aborted || res.ExitCode != 105 {
			t.Fatalf("result = %+v", res)
		}
		if _, err := os.Stat(filepath.Join(dir, "stopped.txt")); err != nil {
			t.Fatal("SIGINT handler did not run")
		}
	})
	t.Run("timeout kills a stubborn process", func(t *testing.T) {
		start := time.Now()
		res, err := (&Local{Binary: fakeK6(t, stubborn), Grace: 200 * time.Millisecond}).Run(context.Background(), Spec{Dir: t.TempDir(), Timeout: 200 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		if !res.TimedOut || res.ExitCode == 0 || time.Since(start) > 5*time.Second {
			t.Fatalf("result = %+v after %s", res, time.Since(start))
		}
	})
	t.Run("missing binary", func(t *testing.T) {
		if _, err := (&Local{Binary: "/nonexistent/k6"}).Run(context.Background(), Spec{Dir: t.TempDir()}); err == nil {
			t.Fatal("expected start error")
		}
	})
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
