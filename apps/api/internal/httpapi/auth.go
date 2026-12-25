package httpapi

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/mcpserver"
)

const (
	ctxKeyUser  = "aat.user"
	ctxKeyActor = "aat.actor"
)

// authenticate resolves the caller to a user row (created on first sight).
func (h *api) authenticate(c *gin.Context) {
	id, err := h.authn.Authenticate(c.Request)
	if err != nil {
		writeError(c, http.StatusUnauthorized, "unauthenticated", "authentication required")
		c.Abort()
		return
	}
	user, err := h.svc.EnsureUser(c.Request.Context(), id)
	if err != nil {
		respondError(c, h.logger, err)
		return
	}
	c.Set(ctxKeyUser, user)
	c.Next()
}

// rateLimit applies the per-user token bucket.
func (h *api) rateLimit(c *gin.Context) {
	ok, wait := h.limiter.allow(userFrom(c).ID)
	if !ok {
		c.Header("Retry-After", retryAfterSeconds(wait))
		writeError(c, http.StatusTooManyRequests, "rate_limited", "too many requests; slow down")
		c.Abort()
		return
	}
	c.Next()
}

// workspace resolves :workspaceId to an Actor. Non-members get 404.
func (h *api) workspace(c *gin.Context) {
	wsID, ok := pathID(c, "workspaceId")
	if !ok {
		return
	}
	actor, err := h.svc.ResolveActor(c.Request.Context(), userFrom(c), wsID, c.ClientIP())
	if err != nil {
		respondError(c, h.logger, err)
		return
	}
	c.Set(ctxKeyActor, actor)
	c.Next()
}

// mcp passes the authenticated user on to the MCP handler.
func (h *api) mcp(handler http.Handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := mcpserver.WithCaller(c.Request.Context(), mcpserver.Caller{User: userFrom(c), IP: c.ClientIP()})
		handler.ServeHTTP(c.Writer, c.Request.WithContext(ctx))
	}
}

// requireAdmin restricts a route group to administrators.
func (h *api) requireAdmin(c *gin.Context) {
	if !userFrom(c).IsAdmin {
		writeError(c, http.StatusForbidden, "forbidden", "administrator access required")
		c.Abort()
		return
	}
	c.Next()
}

func userFrom(c *gin.Context) domain.User {
	u, _ := c.Get(ctxKeyUser)
	user, _ := u.(domain.User)
	return user
}

func actorFrom(c *gin.Context) domain.Actor {
	a, _ := c.Get(ctxKeyActor)
	actor, _ := a.(domain.Actor)
	return actor
}

// pathID parses a positive numeric path parameter, responding 404 otherwise
// (a malformed id names nothing that exists).
func pathID(c *gin.Context, name string) (uint64, bool) {
	id, err := strconv.ParseUint(c.Param(name), 10, 64)
	if err != nil || id == 0 {
		writeError(c, http.StatusNotFound, "not_found", "not found")
		c.Abort()
		return 0, false
	}
	return id, true
}

// queryInt reads an optional non-negative integer query parameter.
func queryInt(c *gin.Context, name string) (int, bool) {
	raw := c.Query(name)
	if raw == "" {
		return 0, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		writeError(c, http.StatusBadRequest, "bad_request", name+" must be a non-negative integer")
		c.Abort()
		return 0, false
	}
	return n, true
}
