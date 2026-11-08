package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// --- collections ---------------------------------------------------------

func (h *api) tree(c *gin.Context) (int, any, error) {
	t, err := h.svc.Tree(c.Request.Context(), actorFrom(c))
	return http.StatusOK, t, err
}

func (h *api) getCollection(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	col, err := h.svc.GetCollection(c.Request.Context(), actorFrom(c), id)
	return http.StatusOK, col, err
}

type createCollectionBody struct {
	ParentID *uint64 `json:"parentId"`
	domain.CollectionSpec
}

func (h *api) createCollection(c *gin.Context) (int, any, error) {
	var body createCollectionBody
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	col, err := h.svc.CreateCollection(c.Request.Context(), actorFrom(c), body.ParentID, body.CollectionSpec)
	return http.StatusCreated, col, err
}

func (h *api) updateCollection(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	var body domain.CollectionSpec
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	col, err := h.svc.UpdateCollection(c.Request.Context(), actorFrom(c), id, body)
	return http.StatusOK, col, err
}

func (h *api) deleteCollection(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	return noContent, nil, h.svc.DeleteCollection(c.Request.Context(), actorFrom(c), id)
}

func (h *api) moveCollection(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	var body struct {
		ParentID *uint64 `json:"parentId"`
		Position int     `json:"position"`
	}
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	col, err := h.svc.MoveCollection(c.Request.Context(), actorFrom(c), id, domain.Move{ParentID: body.ParentID, Position: body.Position})
	return http.StatusOK, col, err
}

func (h *api) duplicateCollection(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	col, err := h.svc.DuplicateCollection(c.Request.Context(), actorFrom(c), id)
	return http.StatusCreated, col, err
}

// --- requests ------------------------------------------------------------

type createRequestBody struct {
	CollectionID uint64 `json:"collectionId"`
	domain.RequestSpec
}

func (h *api) createRequest(c *gin.Context) (int, any, error) {
	var body createRequestBody
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	r, err := h.svc.CreateRequest(c.Request.Context(), actorFrom(c), body.CollectionID, body.RequestSpec)
	return http.StatusCreated, r, err
}

func (h *api) getRequest(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	r, err := h.svc.GetRequest(c.Request.Context(), actorFrom(c), id)
	return http.StatusOK, r, err
}

func (h *api) updateRequest(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	var body domain.RequestSpec
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	r, err := h.svc.UpdateRequest(c.Request.Context(), actorFrom(c), id, body)
	return http.StatusOK, r, err
}

func (h *api) deleteRequest(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	return noContent, nil, h.svc.DeleteRequest(c.Request.Context(), actorFrom(c), id)
}

func (h *api) moveRequest(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	var body struct {
		CollectionID uint64 `json:"collectionId"`
		Position     int    `json:"position"`
	}
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	r, err := h.svc.MoveRequest(c.Request.Context(), actorFrom(c), id, domain.Move{CollectionID: body.CollectionID, Position: body.Position})
	return http.StatusOK, r, err
}

func (h *api) duplicateRequest(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	r, err := h.svc.DuplicateRequest(c.Request.Context(), actorFrom(c), id)
	return http.StatusCreated, r, err
}

// --- environments --------------------------------------------------------

func (h *api) listEnvironments(c *gin.Context) (int, any, error) {
	e, err := h.svc.ListEnvironments(c.Request.Context(), actorFrom(c))
	return http.StatusOK, list(e), err
}

func (h *api) getEnvironment(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	e, err := h.svc.GetEnvironment(c.Request.Context(), actorFrom(c), id)
	return http.StatusOK, e, err
}

func (h *api) createEnvironment(c *gin.Context) (int, any, error) {
	var body domain.EnvironmentInput
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	e, err := h.svc.CreateEnvironment(c.Request.Context(), actorFrom(c), body)
	return http.StatusCreated, e, err
}

func (h *api) updateEnvironment(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	var body domain.EnvironmentInput
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	e, err := h.svc.UpdateEnvironment(c.Request.Context(), actorFrom(c), id, body)
	return http.StatusOK, e, err
}

func (h *api) deleteEnvironment(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	return noContent, nil, h.svc.DeleteEnvironment(c.Request.Context(), actorFrom(c), id)
}

// --- auth profiles -------------------------------------------------------

func (h *api) listAuthProfiles(c *gin.Context) (int, any, error) {
	p, err := h.svc.ListAuthProfiles(c.Request.Context(), actorFrom(c))
	return http.StatusOK, list(p), err
}

// testAuthProfile makes the worker acquire the profile's credential once and
// returns the masked exchange.
func (h *api) testAuthProfile(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	var body struct {
		EnvironmentID *uint64 `json:"environmentId"`
	}
	if c.Request.ContentLength != 0 || c.ContentType() != "" {
		if err := decodeJSON(c, &body); err != nil {
			return 0, nil, err
		}
	}
	res, err := h.svc.TestAuthProfile(c.Request.Context(), actorFrom(c), id, body.EnvironmentID)
	return http.StatusOK, res, err
}

func (h *api) getAuthProfile(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	p, err := h.svc.GetAuthProfile(c.Request.Context(), actorFrom(c), id)
	return http.StatusOK, p, err
}

func (h *api) createAuthProfile(c *gin.Context) (int, any, error) {
	var body domain.AuthProfileInput
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	p, err := h.svc.CreateAuthProfile(c.Request.Context(), actorFrom(c), body)
	return http.StatusCreated, p, err
}

func (h *api) updateAuthProfile(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	var body domain.AuthProfileInput
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	p, err := h.svc.UpdateAuthProfile(c.Request.Context(), actorFrom(c), id, body)
	return http.StatusOK, p, err
}

func (h *api) deleteAuthProfile(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	return noContent, nil, h.svc.DeleteAuthProfile(c.Request.Context(), actorFrom(c), id)
}

// --- load profiles -------------------------------------------------------

func (h *api) listLoadProfiles(c *gin.Context) (int, any, error) {
	p, err := h.svc.ListLoadProfiles(c.Request.Context(), actorFrom(c))
	return http.StatusOK, list(p), err
}

func (h *api) getLoadProfile(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	p, err := h.svc.GetLoadProfile(c.Request.Context(), actorFrom(c), id)
	return http.StatusOK, p, err
}

func (h *api) createLoadProfile(c *gin.Context) (int, any, error) {
	var body domain.LoadProfileSpec
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	p, err := h.svc.CreateLoadProfile(c.Request.Context(), actorFrom(c), body)
	return http.StatusCreated, p, err
}

func (h *api) updateLoadProfile(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	var body domain.LoadProfileSpec
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	p, err := h.svc.UpdateLoadProfile(c.Request.Context(), actorFrom(c), id, body)
	return http.StatusOK, p, err
}

func (h *api) deleteLoadProfile(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	return noContent, nil, h.svc.DeleteLoadProfile(c.Request.Context(), actorFrom(c), id)
}
