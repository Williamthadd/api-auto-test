// Command worker executes queued load-test runs and debug sends with k6.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/config"
	"github.com/williamthadd/api-auto-test/apps/api/internal/database"
	"github.com/williamthadd/api-auto-test/apps/api/internal/guard"
	"github.com/williamthadd/api-auto-test/apps/api/internal/logging"
	"github.com/williamthadd/api-auto-test/apps/api/internal/queue"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
	"github.com/williamthadd/api-auto-test/apps/api/internal/runner"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
	"github.com/williamthadd/api-auto-test/apps/api/internal/version"
	"github.com/williamthadd/api-auto-test/apps/api/internal/worker"
)

const (
	heartbeatEvery = 5 * time.Second
	staleAfter     = time.Minute
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "worker:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger := logging.New(os.Stdout, cfg.LogLevel, cfg.LogFormat).With("service", "worker")
	slog.SetDefault(logger)

	k6Path, err := findK6(cfg.K6Binary)
	if err != nil {
		return err
	}
	k6Version := k6VersionOf(k6Path)
	if !strings.HasPrefix(k6Version, "k6 v1.") {
		logger.Warn("k6 is not a v1.x release; the engine is verified against the version pinned in the Makefile",
			"k6", k6Path, "version", k6Version)
	}
	engineDir, err := filepath.Abs(cfg.EngineDir)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := database.Open(cfg.MySQLDSN)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	rdb, err := queue.NewRedis(cfg.RedisURL)
	if err != nil {
		return err
	}
	defer func() { _ = rdb.Close() }()

	g, err := guard.New(cfg.AllowPrivateTargets, cfg.GuardBlockedCIDRs, nil)
	if err != nil {
		return err
	}
	var loopbackIP string
	// Only with private targets allowed: otherwise localhost is refused anyway.
	if cfg.LoopbackTargetHost != "" && cfg.AllowPrivateTargets {
		if loopbackIP, err = resolveIP(ctx, cfg.LoopbackTargetHost); err != nil {
			return fmt.Errorf("LOOPBACK_TARGET_HOST: %w", err)
		}
		logger.Info("localhost targets are redirected", "host", cfg.LoopbackTargetHost, "ip", loopbackIP)
	}
	id := workerID()
	svc := service.New(repository.NewStore(db), cfg.Keyring, cfg.Limits, logger)
	w := worker.New(worker.Config{
		ID: id, LoadSlots: cfg.WorkerLoadSlots, DebugSlots: cfg.WorkerDebugSlots, FlowSlots: cfg.WorkerFlowSlots,
		WorkDir: cfg.WorkDir, EngineDir: engineDir, BlockedCIDRs: g.BlockedCIDRs(), LoopbackIP: loopbackIP, Limits: cfg.Limits,
		DebugTimeout: cfg.DebugTimeout, MaxRunDuration: cfg.MaxRunDuration,
		UserAgent: "api-auto-test/" + version.Get().Version + " (k6)",
	}, svc, queue.NewQueue(rdb, ""), &runner.Local{Binary: k6Path}, logger)

	registry := queue.NewWorkerRegistry(rdb, "")
	beat := func() {
		bctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if err := registry.Heartbeat(bctx, id, staleAfter); err != nil {
			logger.Warn("heartbeat failed", "error", err)
		}
	}
	beat()
	go func() {
		t := time.NewTicker(heartbeatEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				beat()
			}
		}
	}()

	logger.Info("worker started", "worker_id", id, "version", version.Get().Version, "k6", k6Path, "k6_version", k6Version,
		"load_slots", cfg.WorkerLoadSlots, "debug_slots", cfg.WorkerDebugSlots, "flow_slots", cfg.WorkerFlowSlots, "allow_private_targets", cfg.AllowPrivateTargets)
	err = w.Run(ctx)

	rctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if derr := registry.Remove(rctx, id); derr != nil {
		logger.Warn("deregister failed", "error", derr)
	}
	logger.Info("stopped")
	return err
}

// resolveIP returns one address of host, preferring IPv4.
func resolveIP(ctx context.Context, host string) (string, error) {
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(rctx, "ip", host)
	if err != nil {
		return "", fmt.Errorf("resolve %q: %w", host, err)
	}
	if len(addrs) == 0 {
		return "", fmt.Errorf("resolve %q: no addresses", host)
	}
	for _, a := range addrs {
		if a.Unmap().Is4() {
			return a.Unmap().String(), nil
		}
	}
	return addrs[0].String(), nil
}

// findK6 resolves the k6 binary. An explicit K6_BIN is used as given. When it
// is left at the default, the pinned build from `make tools` (./bin/k6) wins
// over whatever k6 happens to be on PATH, so a newer or older system k6
// cannot silently change behavior.
func findK6(configured string) (string, error) {
	candidates := []string{configured}
	if configured == "k6" {
		candidates = []string{"./bin/k6", "k6"}
	}
	var last error
	for _, c := range candidates {
		p, err := exec.LookPath(c)
		if err != nil {
			last = err
			continue
		}
		return filepath.Abs(p)
	}
	return "", fmt.Errorf("k6 binary %q not found (install it with `make tools` or set K6_BIN): %w", configured, last)
}

// k6VersionOf returns the first line of `k6 version`, or "unknown".
func k6VersionOf(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output() //nolint:gosec // path was resolved from trusted config
	if err != nil {
		return "unknown"
	}
	line, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(line)
}

func workerID() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "worker"
	}
	return host + "-" + strconv.Itoa(os.Getpid())
}
