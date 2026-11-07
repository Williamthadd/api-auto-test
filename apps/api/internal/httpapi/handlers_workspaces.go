package httpapi

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

type meResponse struct {
	User       domain.User        `json:"user"`
	Workspaces []domain.Workspace `json:"workspaces"`
}

func (h *api) me(c *gin.Context) (int, any, error) {
	user := userFrom(c)
	wss, err := h.svc.ListWorkspaces(c.Request.Context(), user)
	if err != nil {
		return 0, nil, err
	}
	if wss == nil {
		wss = []domain.Workspace{}
	}
	return http.StatusOK, meResponse{User: user, Workspaces: wss}, nil
}

func (h *api) listWorkspaces(c *gin.Context) (int, any, error) {
	wss, err := h.svc.ListWorkspaces(c.Request.Context(), userFrom(c))
	return http.StatusOK, list(wss), err
}

type nameBody struct {
	Name string `json:"name"`
}

func (h *api) createWorkspace(c *gin.Context) (int, any, error) {
	var body nameBody
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	w, err := h.svc.CreateWorkspace(c.Request.Context(), userFrom(c), body.Name, c.ClientIP())
	return http.StatusCreated, w, err
}

func (h *api) getWorkspace(c *gin.Context) (int, any, error) {
	w, err := h.svc.GetWorkspace(c.Request.Context(), actorFrom(c))
	return http.StatusOK, w, err
}

func (h *api) renameWorkspace(c *gin.Context) (int, any, error) {
	var body nameBody
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	w, err := h.svc.RenameWorkspace(c.Request.Context(), actorFrom(c), body.Name)
	return http.StatusOK, w, err
}

func (h *api) listMembers(c *gin.Context) (int, any, error) {
	m, err := h.svc.ListMembers(c.Request.Context(), actorFrom(c))
	return http.StatusOK, list(m), err
}

func (h *api) addMember(c *gin.Context) (int, any, error) {
	var body struct {
		Email string      `json:"email"`
		Role  domain.Role `json:"role"`
	}
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	m, err := h.svc.AddMember(c.Request.Context(), actorFrom(c), body.Email, body.Role)
	return http.StatusCreated, m, err
}

func (h *api) updateMember(c *gin.Context) (int, any, error) {
	userID, err := idParam(c, "userId")
	if err != nil {
		return 0, nil, err
	}
	var body struct {
		Role domain.Role `json:"role"`
	}
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	return noContent, nil, h.svc.UpdateMemberRole(c.Request.Context(), actorFrom(c), userID, body.Role)
}

func (h *api) removeMember(c *gin.Context) (int, any, error) {
	userID, err := idParam(c, "userId")
	if err != nil {
		return 0, nil, err
	}
	return noContent, nil, h.svc.RemoveMember(c.Request.Context(), actorFrom(c), userID)
}

func (h *api) getQuota(c *gin.Context) (int, any, error) {
	q, err := h.svc.GetQuota(c.Request.Context(), actorFrom(c))
	return http.StatusOK, q, err
}

func (h *api) listAllowlist(c *gin.Context) (int, any, error) {
	l, err := h.svc.ListAllowlist(c.Request.Context(), actorFrom(c))
	return http.StatusOK, list(l), err
}

func (h *api) addAllowlist(c *gin.Context) (int, any, error) {
	var body struct {
		Host         string `json:"host"`
		VerifyMethod string `json:"verifyMethod"`
	}
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	e, err := h.svc.AddAllowlistHost(c.Request.Context(), actorFrom(c), body.Host, body.VerifyMethod)
	return http.StatusCreated, e, err
}

func (h *api) removeAllowlist(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	return noContent, nil, h.svc.RemoveAllowlistHost(c.Request.Context(), actorFrom(c), id)
}

type auditPage struct {
	Items      []domain.AuditEntry `json:"items"`
	NextBefore *uint64             `json:"nextBefore"`
}

func (h *api) listAuditLogs(c *gin.Context) (int, any, error) {
	limit, ok := queryInt(c, "limit")
	if !ok {
		return 0, nil, handledError{}
	}
	var before uint64
	if raw := c.Query("before"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return 0, nil, badRequest("before must be an audit log id")
		}
		before = n
	}
	if limit == 0 {
		limit = 50
	}
	items, err := h.svc.ListAuditLogs(c.Request.Context(), actorFrom(c), before, limit)
	if err != nil {
		return 0, nil, err
	}
	page := auditPage{Items: items}
	if page.Items == nil {
		page.Items = []domain.AuditEntry{}
	}
	if len(items) == min(limit, 100) && len(items) > 0 {
		last := items[len(items)-1].ID
		page.NextBefore = &last
	}
	return http.StatusOK, page, nil
}

func (h *api) adminUpdateQuota(c *gin.Context) (int, any, error) {
	wsID, err := idParam(c, "workspaceId")
	if err != nil {
		return 0, nil, err
	}
	var body domain.Quota
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	q, err := h.svc.AdminUpdateQuota(c.Request.Context(), userFrom(c), wsID, body, c.ClientIP())
	return http.StatusOK, q, err
}

func (h *api) adminVerifyAllowlist(c *gin.Context) (int, any, error) {
	p, ok := ids(c, "workspaceId", "id")
	if !ok {
		return 0, nil, handledError{}
	}
	e, err := h.svc.AdminVerifyAllowlistHost(c.Request.Context(), userFrom(c), p[0], p[1], c.ClientIP())
	return http.StatusOK, e, err
}
