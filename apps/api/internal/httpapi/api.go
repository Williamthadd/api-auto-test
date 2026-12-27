package httpapi

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/williamthadd/api-auto-test/apps/api/internal/aichat"
	"github.com/williamthadd/api-auto-test/apps/api/internal/authn"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
)

// api holds the resource handlers.
type api struct {
	svc       *service.Service
	authn     authn.Authenticator
	logger    *slog.Logger
	limiter   *userLimiter
	events    RunEvents
	chat      *aichat.Engine
	wsOrigins []string
}

type listResponse[T any] struct {
	Items []T `json:"items"`
}

func list[T any](items []T) listResponse[T] {
	if items == nil {
		items = []T{}
	}
	return listResponse[T]{Items: items}
}

// handle adapts a handler returning (status, body, error).
func (h *api) handle(fn func(c *gin.Context) (int, any, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		status, body, err := fn(c)
		if err != nil {
			if errors.As(err, new(handledError)) {
				return
			}
			respondError(c, h.logger, err)
			return
		}
		if body == nil {
			c.Status(status)
			return
		}
		c.JSON(status, body)
	}
}

// registerRoutes mounts the authenticated resource API under v1.
func (h *api) registerRoutes(v1 *gin.RouterGroup) {
	authed := v1.Group("", h.authenticate, h.rateLimit)
	authed.GET("/me", h.handle(h.me))
	authed.GET("/workspaces", h.handle(h.listWorkspaces))
	authed.POST("/workspaces", h.handle(h.createWorkspace))

	ws := authed.Group("/workspaces/:workspaceId", h.workspace)
	ws.GET("", h.handle(h.getWorkspace))
	ws.PUT("", h.handle(h.renameWorkspace))
	ws.GET("/members", h.handle(h.listMembers))
	ws.POST("/members", h.handle(h.addMember))
	ws.PUT("/members/:userId", h.handle(h.updateMember))
	ws.DELETE("/members/:userId", h.handle(h.removeMember))
	ws.GET("/quota", h.handle(h.getQuota))
	ws.GET("/allowlist", h.handle(h.listAllowlist))
	ws.POST("/allowlist", h.handle(h.addAllowlist))
	ws.DELETE("/allowlist/:id", h.handle(h.removeAllowlist))
	ws.GET("/audit-logs", h.handle(h.listAuditLogs))
	ws.GET("/mcp-activities", h.handle(h.listMCPActivities))
	ws.GET("/mcp-activities/:id", h.handle(h.getMCPActivity))

	ws.GET("/collections", h.handle(h.tree))
	ws.POST("/collections", h.handle(h.createCollection))
	ws.GET("/collections/:id", h.handle(h.getCollection))
	ws.PUT("/collections/:id", h.handle(h.updateCollection))
	ws.DELETE("/collections/:id", h.handle(h.deleteCollection))
	ws.POST("/collections/:id/move", h.handle(h.moveCollection))
	ws.POST("/collections/:id/duplicate", h.handle(h.duplicateCollection))

	ws.POST("/requests", h.handle(h.createRequest))
	ws.GET("/requests/:id", h.handle(h.getRequest))
	ws.PUT("/requests/:id", h.handle(h.updateRequest))
	ws.DELETE("/requests/:id", h.handle(h.deleteRequest))
	ws.POST("/requests/:id/move", h.handle(h.moveRequest))
	ws.POST("/requests/:id/send", h.handle(h.sendRequest))
	ws.POST("/requests/:id/script/validate", h.handle(h.validateScript))
	ws.POST("/script/validate", h.handle(h.validateScript))
	ws.POST("/requests/:id/script/dry-run", h.handle(h.dryRunScript))
	ws.POST("/requests/:id/duplicate", h.handle(h.duplicateRequest))

	ws.GET("/environments", h.handle(h.listEnvironments))
	ws.POST("/environments", h.handle(h.createEnvironment))
	ws.GET("/environments/:id", h.handle(h.getEnvironment))
	ws.PUT("/environments/:id", h.handle(h.updateEnvironment))
	ws.DELETE("/environments/:id", h.handle(h.deleteEnvironment))

	ws.GET("/auth-profiles", h.handle(h.listAuthProfiles))
	ws.POST("/auth-profiles", h.handle(h.createAuthProfile))
	ws.GET("/auth-profiles/:id", h.handle(h.getAuthProfile))
	ws.PUT("/auth-profiles/:id", h.handle(h.updateAuthProfile))
	ws.DELETE("/auth-profiles/:id", h.handle(h.deleteAuthProfile))
	ws.POST("/auth-profiles/:id/test", h.handle(h.testAuthProfile))

	ws.GET("/load-profiles", h.handle(h.listLoadProfiles))
	ws.POST("/load-profiles", h.handle(h.createLoadProfile))
	ws.GET("/load-profiles/:id", h.handle(h.getLoadProfile))
	ws.PUT("/load-profiles/:id", h.handle(h.updateLoadProfile))
	ws.DELETE("/load-profiles/:id", h.handle(h.deleteLoadProfile))

	ws.GET("/flows", h.handle(h.listFlows))
	ws.POST("/flows", h.handle(h.createFlow))
	ws.GET("/flows/:id", h.handle(h.getFlow))
	ws.PUT("/flows/:id", h.handle(h.updateFlow))
	ws.DELETE("/flows/:id", h.handle(h.deleteFlow))
	ws.POST("/flows/:id/run", h.handle(h.startFlow))

	ws.GET("/datasets", h.handle(h.listDatasets))
	ws.POST("/datasets", h.handle(h.uploadDataset))
	ws.GET("/datasets/:id", h.handle(h.getDataset))
	ws.GET("/datasets/:id/preview", h.handle(h.previewDataset))
	ws.DELETE("/datasets/:id", h.handle(h.deleteDataset))

	ws.POST("/runs", h.handle(h.startRun))
	ws.GET("/runs", h.handle(h.listRuns))
	ws.GET("/runs/:runId", h.handle(h.getRun))
	ws.GET("/runs/:runId/metrics", h.handle(h.runMetrics))
	ws.GET("/runs/:runId/logs", h.handle(h.runLogs))
	ws.GET("/runs/:runId/steps", h.handle(h.runSteps))
	ws.GET("/runs/:runId/steps/:nodeId", h.handle(h.runStep))
	ws.POST("/runs/:runId/abort", h.handle(h.abortRun))
	ws.DELETE("/runs/:runId", h.handle(h.deleteRun))
	ws.POST("/runs/delete", h.handle(h.deleteRuns))
	ws.GET("/runs/:runId/stream", h.streamRun)

	if h.chat != nil {
		authed.GET("/ai/providers", h.handle(h.listAIProviders))
		authed.PUT("/ai/connections/:provider", h.handle(h.connectAIProvider))
		authed.DELETE("/ai/connections/:provider", h.handle(h.disconnectAIProvider))
		authed.GET("/ai/connections/:provider/models", h.handle(h.listAIModels))
		authed.POST("/ai/connections/:provider/login", h.handle(h.startAILogin))
		authed.DELETE("/ai/connections/:provider/login", h.handle(h.cancelAILogin))
		v1.GET(aiLoginPath+":provider", h.finishAILogin)
		ws.GET("/ai-chats", h.handle(h.listAIChats))
		ws.POST("/ai-chats", h.handle(h.createAIChat))
		ws.GET("/ai-chats/:id", h.handle(h.getAIChat))
		ws.DELETE("/ai-chats/:id", h.handle(h.deleteAIChat))
		ws.POST("/ai-chats/:id/messages", h.sendAIMessage)
		ws.POST("/ai-chats/:id/decision", h.decideAIDelete)
	}

	admin := authed.Group("/admin", h.requireAdmin)
	admin.PUT("/workspaces/:workspaceId/quota", h.handle(h.adminUpdateQuota))
	admin.POST("/workspaces/:workspaceId/allowlist/:id/verify", h.handle(h.adminVerifyAllowlist))
}

// ids parses path parameters; ok is false when a response was already written.
func ids(c *gin.Context, names ...string) ([]uint64, bool) {
	out := make([]uint64, len(names))
	for i, n := range names {
		id, ok := pathID(c, n)
		if !ok {
			return nil, false
		}
		out[i] = id
	}
	return out, true
}

// handledError marks a response already written by a helper (e.g. pathID).
type handledError struct{}

func (handledError) Error() string { return "response already written" }

// idParam returns the :id path parameter or handledError.
func idParam(c *gin.Context, name string) (uint64, error) {
	id, ok := pathID(c, name)
	if !ok {
		return 0, handledError{}
	}
	return id, nil
}

var noContent = http.StatusNoContent
