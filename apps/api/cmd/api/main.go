// Command api serves the HTTP API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/williamthadd/api-auto-test/apps/api/internal/ai"
	"github.com/williamthadd/api-auto-test/apps/api/internal/aichat"
	"github.com/williamthadd/api-auto-test/apps/api/internal/authn"
	"github.com/williamthadd/api-auto-test/apps/api/internal/config"
	"github.com/williamthadd/api-auto-test/apps/api/internal/database"
	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/guard"
	"github.com/williamthadd/api-auto-test/apps/api/internal/httpapi"
	"github.com/williamthadd/api-auto-test/apps/api/internal/logging"
	"github.com/williamthadd/api-auto-test/apps/api/internal/mcpserver"
	"github.com/williamthadd/api-auto-test/apps/api/internal/queue"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
	"github.com/williamthadd/api-auto-test/apps/api/internal/version"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "api:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger := logging.New(os.Stdout, cfg.LogLevel, cfg.LogFormat).With("service", "api")
	slog.SetDefault(logger)
	gin.SetMode(gin.ReleaseMode)

	var authenticator authn.Authenticator
	switch cfg.AuthMode {
	case config.AuthModeDev:
		authenticator = authn.Dev{}
		logger.Warn("AUTH_MODE=dev: every request is authenticated as the local dev user")
	default:
		return fmt.Errorf("AUTH_MODE=%s is not implemented yet (planned for phase 8)", cfg.AuthMode)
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
	q := queue.NewQueue(rdb, "")
	svc := service.New(repository.NewStore(db), cfg.Keyring, cfg.Limits, logger)
	svc.EnableRuns(q, g, service.RunPolicy{
		RequireAllowlist: cfg.RequireAllowlist, RunsDisabled: cfg.RunsDisabled, DebugTimeout: cfg.DebugTimeout,
	})
	if cfg.AllowPrivateTargets {
		logger.Warn("ALLOW_PRIVATE_TARGETS=true: runs may target private and loopback addresses")
	}
	if cfg.AuthMode == config.AuthModeDev {
		if err := provisionDev(ctx, svc); err != nil {
			// Not fatal: MySQL may still be starting; the first request retries user creation.
			logger.Warn("dev provisioning failed; is MySQL migrated (`make migrate-up`)?", "error", err)
		}
	}

	if cfg.AITestProviderURL != "" {
		logger.Warn("AI_TEST_PROVIDER_URL is set: the AI chat talks to a test server, not to the real providers")
	}
	chat := aichat.New(svc, mcpserver.NewLocal(svc, logger), aiClients(cfg), logger)

	router := httpapi.NewRouter(httpapi.Deps{
		Config: cfg,
		Logger: logger,
		Checkers: []httpapi.Checker{
			{Name: "mysql", Check: db.PingContext},
			{Name: "redis", Check: func(ctx context.Context) error { return rdb.Ping(ctx).Err() }},
		},
		Workers:       queue.NewWorkerRegistry(rdb, ""),
		Service:       svc,
		Authenticator: authenticator,
		Events:        q,
		Chat:          chat,
	})
	srv := httpapi.NewServer(cfg.HTTPAddr, router, logger)
	srv.RegisterOnShutdown(chat.Stop) // an answer can take longer than the shutdown may

	errCh := make(chan error, 1)
	go func() {
		logger.Info("api listening", "addr", cfg.HTTPAddr, "version", version.Get().Version, "config", cfg)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	logger.Info("shutting down", "timeout", cfg.ShutdownTimeout)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	logger.Info("stopped")
	return nil
}

// provisionDev creates the dev user and its workspace if missing.
func provisionDev(ctx context.Context, svc *service.Service) error {
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	user, err := svc.EnsureUser(pctx, authn.DevIdentity)
	if err != nil {
		return err
	}
	return svc.EnsureDevWorkspace(pctx, user)
}

// aiClients returns the providers of the AI chat. A test server has all of them, each
// below its own path.
func aiClients(cfg config.Config) map[domain.AIProvider]ai.Client {
	at := func(path string) string {
		if cfg.AITestProviderURL == "" {
			return ""
		}
		return cfg.AITestProviderURL + path
	}
	clients := map[domain.AIProvider]ai.Client{
		domain.AIClaude:     ai.NewAnthropic(cfg.AITestProviderURL),
		domain.AIOpenAI:     ai.NewOpenAI(at("/openai")),
		domain.AIOpenRouter: ai.NewOpenRouter(at("/openrouter")),
	}
	if !cfg.IsProduction() { // OpenAI allows it only for apps on the person's own computer
		clients[domain.AIChatGPT] = ai.NewChatGPT(at("/chatgpt"))
	}
	return clients
}
