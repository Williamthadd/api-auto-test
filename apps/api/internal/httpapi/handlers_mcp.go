package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

type activityPage struct {
	Items    []domain.MCPActivity `json:"items"`
	Total    int64                `json:"total"`
	Page     int                  `json:"page"`
	PageSize int                  `json:"pageSize"`
}

// listMCPActivities returns what AI tools did through the MCP server.
func (h *api) listMCPActivities(c *gin.Context) (int, any, error) {
	page, ok := queryInt(c, "page")
	if !ok {
		return 0, nil, handledError{}
	}
	limit, ok := queryInt(c, "limit")
	if !ok {
		return 0, nil, handledError{}
	}
	if c.Query("page") == "" {
		page = 1
	}
	if c.Query("limit") == "" {
		limit = 50
	}
	items, total, err := h.svc.ListMCPActivities(c.Request.Context(), actorFrom(c), c.Query("filter"), page, limit)
	return http.StatusOK, activityPage{Items: items, Total: total, Page: page, PageSize: limit}, err
}

func (h *api) getMCPActivity(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	out, err := h.svc.GetMCPActivity(c.Request.Context(), actorFrom(c), id)
	return http.StatusOK, out, err
}
