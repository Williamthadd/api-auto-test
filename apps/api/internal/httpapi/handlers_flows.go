package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

func (h *api) listFlows(c *gin.Context) (int, any, error) {
	f, err := h.svc.ListFlows(c.Request.Context(), actorFrom(c))
	return http.StatusOK, list(f), err
}

func (h *api) getFlow(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	f, err := h.svc.GetFlow(c.Request.Context(), actorFrom(c), id)
	return http.StatusOK, f, err
}

func (h *api) createFlow(c *gin.Context) (int, any, error) {
	var body domain.FlowSpec
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	f, err := h.svc.CreateFlow(c.Request.Context(), actorFrom(c), body)
	return http.StatusCreated, f, err
}

func (h *api) updateFlow(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	var body domain.FlowSpec
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	f, err := h.svc.UpdateFlow(c.Request.Context(), actorFrom(c), id, body)
	return http.StatusOK, f, err
}

func (h *api) deleteFlow(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	return noContent, nil, h.svc.DeleteFlow(c.Request.Context(), actorFrom(c), id)
}

// startFlow queues a run of the saved flow. Its progress is on /runs/:runId.
func (h *api) startFlow(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	var body domain.StartFlowInput
	if c.Request.ContentLength != 0 || c.ContentType() != "" {
		if err := decodeJSON(c, &body); err != nil {
			return 0, nil, err
		}
	}
	run, err := h.svc.StartFlow(c.Request.Context(), actorFrom(c), id, body)
	return http.StatusAccepted, run, err
}

func (h *api) runSteps(c *gin.Context) (int, any, error) {
	id, err := runParam(c)
	if err != nil {
		return 0, nil, err
	}
	steps, err := h.svc.RunSteps(c.Request.Context(), actorFrom(c), id)
	return http.StatusOK, list(steps), err
}

func (h *api) runStep(c *gin.Context) (int, any, error) {
	id, err := runParam(c)
	if err != nil {
		return 0, nil, err
	}
	step, err := h.svc.RunStep(c.Request.Context(), actorFrom(c), id, c.Param("nodeId"))
	return http.StatusOK, step, err
}
