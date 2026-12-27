// Package httpapi wires the Gin router, middleware and HTTP handlers.
//
// (The directory is named httpapi rather than http to avoid shadowing
// net/http in every file; see docs/decisions.md.)
package httpapi

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/williamthadd/api-auto-test/apps/api/internal/aichat"
	"github.com/williamthadd/api-auto-test/apps/api/internal/authn"
	"github.com/williamthadd/api-auto-test/apps/api/internal/config"
	"github.com/williamthadd/api-auto-test/apps/api/internal/mcpserver"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
)

// Deps are the collaborators the router needs.
type Deps struct {
	Config   config.Config
	Logger   *slog.Logger
	Checkers []Checker
	// Workers is optional; when nil, worker availability is not reported.
	Workers WorkerCounter
	// Service and Authenticator enable the resource API. Without them only
	// the health endpoints are mounted (used by tests of the middleware).
	Service       *service.Service
	Authenticator authn.Authenticator
	// Events enables the live run stream (WebSocket).
	Events RunEvents
	// Chat enables the AI chat.
	Chat *aichat.Engine
}

// WorkerHeartbeatWindow is how recent a worker heartbeat must be to count as alive.
const WorkerHeartbeatWindow = 15 * time.Second

// NewRouter builds the HTTP handler. Callers must set the Gin mode
// (gin.SetMode) once at startup; NewRouter does not touch global state.
func NewRouter(d Deps) *gin.Engine {
	r := gin.New()
	r.HandleMethodNotAllowed = true
	r.ContextWithFallback = true
	// Trust no proxy headers until a deployment explicitly configures them.
	_ = r.SetTrustedProxies(nil)

	r.Use(
		requestID(),
		accessLog(d.Logger, "/healthz", "/readyz"),
		recovery(d.Logger),
		secureHeaders(d.Config.IsProduction()),
		corsPolicy(d.Config.CORSAllowedOrigins),
		bodyLimit(d.Config.MaxRequestBodyBytes),
	)

	h := &healthHandler{
		logger:       d.Logger,
		env:          string(d.Config.Env),
		checkers:     d.Checkers,
		workers:      d.Workers,
		workerWindow: WorkerHeartbeatWindow,
	}
	r.GET("/healthz", h.liveness)
	r.GET("/readyz", h.readiness)

	v1 := r.Group("/api/v1")
	v1.GET("/health", h.details)
	if d.Service != nil && d.Authenticator != nil {
		a := &api{svc: d.Service, authn: d.Authenticator, logger: d.Logger, events: d.Events, chat: d.Chat,
			limiter:   newUserLimiter(d.Config.RateLimitRPS, d.Config.RateLimitBurst),
			wsOrigins: originHosts(d.Config.CORSAllowedOrigins)}
		a.registerRoutes(v1)

		// The MCP server for AI tools. It speaks its own protocol, so it has no version in the path.
		mcp := a.mcp(mcpserver.Handler(d.Service, d.Logger, d.Config.MaxRequestBodyBytes))
		for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
			r.Handle(method, "/api/mcp", a.authenticate, a.rateLimit, mcp)
		}
	}

	r.NoRoute(func(c *gin.Context) {
		writeError(c, http.StatusNotFound, "not_found", "route not found")
	})
	r.NoMethod(func(c *gin.Context) {
		writeError(c, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	})
	return r
}

// NewServer returns an http.Server with timeouts that protect against slow
// clients. WriteTimeout is revisited when the WebSocket stream endpoint lands.
func NewServer(addr string, handler http.Handler, logger *slog.Logger) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
}
