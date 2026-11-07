// Command worker executes queued load-test runs and debug sends with k6.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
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

	k6Path, err := exec.LookPath(cfg.K6Binary)
	if err != nil && cfg.K6Binary == "k6" {
		k6Path, err = exec.LookPath("./bin/k6") // `make tools` installs it here
	}
	if err != nil {
		return fmt.Errorf("k6 binary %q not found (install it with `make tools` or set K6_BIN): %w", cfg.K6Binary, err)
	}
	if k6Path, err = filepath.Abs(k6Path); err != nil {
		return err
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
	id := workerID()
	svc := service.New(repository.NewStore(db), cfg.Keyring, cfg.Limits, logger)
	w := worker.New(worker.Config{
		ID: id, LoadSlots: cfg.WorkerLoadSlots, DebugSlots: cfg.WorkerDebugSlots,
		WorkDir: cfg.WorkDir, EngineDir: engineDir, BlockedCIDRs: g.BlockedCIDRs(), Limits: cfg.Limits,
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

	logger.Info("worker started", "worker_id", id, "version", version.Get().Version, "k6", k6Path,
		"load_slots", cfg.WorkerLoadSlots, "debug_slots", cfg.WorkerDebugSlots, "allow_private_targets", cfg.AllowPrivateTargets)
	err = w.Run(ctx)

	rctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if derr := registry.Remove(rctx, id); derr != nil {
		logger.Warn("deregister failed", "error", derr)
	}
	logger.Info("stopped")
	return err
}

func workerID() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "worker"
	}
	return host + "-" + strconv.Itoa(os.Getpid())
}
