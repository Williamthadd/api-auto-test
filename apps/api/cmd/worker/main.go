// Command worker executes queued load-test runs with k6.
//
// Job consumption arrives in phase 2; for now the worker registers itself via
// heartbeats so the API (and UI) can report worker availability.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/config"
	"github.com/williamthadd/api-auto-test/apps/api/internal/logging"
	"github.com/williamthadd/api-auto-test/apps/api/internal/queue"
	"github.com/williamthadd/api-auto-test/apps/api/internal/version"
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	rdb, err := queue.NewRedis(cfg.RedisURL)
	if err != nil {
		return err
	}
	defer func() { _ = rdb.Close() }()

	id := workerID()
	registry := queue.NewWorkerRegistry(rdb, "")
	logger.Info("worker started", "worker_id", id, "version", version.Get().Version)

	beat := func() {
		bctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if err := registry.Heartbeat(bctx, id, staleAfter); err != nil {
			logger.Warn("heartbeat failed", "error", err)
		}
	}
	beat()

	ticker := time.NewTicker(heartbeatEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			rctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := registry.Remove(rctx, id); err != nil {
				logger.Warn("deregister failed", "error", err)
			}
			logger.Info("stopped")
			return nil
		case <-ticker.C:
			beat()
		}
	}
}

func workerID() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "worker"
	}
	return host + "-" + strconv.Itoa(os.Getpid())
}
