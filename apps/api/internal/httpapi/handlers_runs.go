package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/queue"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
)

// RunEvents subscribes to live run events (implemented by *queue.Queue).
type RunEvents interface {
	Subscribe(ctx context.Context, publicID string) (*queue.Subscription, error)
}

var runIDRe = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`) // ULID

func runParam(c *gin.Context) (string, error) {
	id := c.Param("runId")
	if !runIDRe.MatchString(id) {
		writeError(c, http.StatusNotFound, "not_found", "run not found")
		c.Abort()
		return "", handledError{}
	}
	return id, nil
}

func (h *api) startRun(c *gin.Context) (int, any, error) {
	var body domain.StartRunInput
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	run, err := h.svc.StartRun(c.Request.Context(), actorFrom(c), body)
	return http.StatusAccepted, run, err
}

func (h *api) sendRequest(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	var body domain.SendInput
	if c.Request.ContentLength != 0 || c.ContentType() != "" {
		if err := decodeJSON(c, &body); err != nil {
			return 0, nil, err
		}
	}
	res, err := h.svc.SendRequest(c.Request.Context(), actorFrom(c), id, body)
	return http.StatusOK, res, err
}

// validateScript checks hooks script text without running it. It is served
// both per request (/requests/:id/script/validate) and for a folder's script
// (/script/validate).
func (h *api) validateScript(c *gin.Context) (int, any, error) {
	if c.Param("id") != "" {
		if _, err := idParam(c, "id"); err != nil {
			return 0, nil, err
		}
	}
	var body struct {
		Script string `json:"script"`
	}
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	res, err := h.svc.ValidateHooks(c.Request.Context(), actorFrom(c), body.Script)
	return http.StatusOK, res, err
}

// dryRunScript resolves a request through the engine with the user's hooks.
func (h *api) dryRunScript(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	var body domain.DryRunInput
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	res, err := h.svc.DryRun(c.Request.Context(), actorFrom(c), id, body)
	return http.StatusOK, res, err
}

type runsPage struct {
	Items      []domain.Run `json:"items"`
	NextBefore *uint64      `json:"nextBefore"`
	// Set when the list is requested by page number.
	Total    *int64 `json:"total,omitempty"`
	Page     int    `json:"page,omitempty"`
	PageSize int    `json:"pageSize,omitempty"`
}

// listRuns pages by number with ?page=N (and returns the total), or by cursor with ?before=.
func (h *api) listRuns(c *gin.Context) (int, any, error) {
	limit, ok := queryInt(c, "limit")
	if !ok {
		return 0, nil, handledError{}
	}
	f := service.RunFilter{Kind: domain.RunKind(c.Query("kind")), Status: domain.RunStatus(c.Query("status")), Limit: limit}
	if raw := c.Query("requestId"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return 0, nil, badRequest("requestId must be a number")
		}
		f.RequestID = &n
	}
	if raw := c.Query("flowId"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return 0, nil, badRequest("flowId must be a number")
		}
		f.FlowID = &n
	}
	if raw := c.Query("page"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			return 0, nil, badRequest("page must be a number")
		}
		runs, total, err := h.svc.ListRunsPage(c.Request.Context(), actorFrom(c), f, n)
		if err != nil {
			return 0, nil, err
		}
		size := limit
		if size <= 0 || size > service.MaxRunsPage {
			size = 50
		}
		return http.StatusOK, runsPage{Items: nonNilRuns(runs), Total: &total, Page: n, PageSize: size}, nil
	}
	if raw := c.Query("before"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return 0, nil, badRequest("before must be a cursor from nextBefore")
		}
		f.Before = n
	}
	runs, next, err := h.svc.ListRuns(c.Request.Context(), actorFrom(c), f)
	if err != nil {
		return 0, nil, err
	}
	page := runsPage{Items: nonNilRuns(runs)}
	if next != 0 {
		page.NextBefore = &next
	}
	return http.StatusOK, page, nil
}

func nonNilRuns(runs []domain.Run) []domain.Run {
	if runs == nil {
		return []domain.Run{}
	}
	return runs
}

func (h *api) deleteRun(c *gin.Context) (int, any, error) {
	id, err := runParam(c)
	if err != nil {
		return 0, nil, err
	}
	_, err = h.svc.DeleteRuns(c.Request.Context(), actorFrom(c), []string{id})
	return noContent, nil, err
}

// deleteRuns removes several finished runs: {"ids": [...]} → {"deleted": n}.
func (h *api) deleteRuns(c *gin.Context) (int, any, error) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	for _, id := range body.IDs {
		if !runIDRe.MatchString(id) {
			return 0, nil, domain.NotFound("run")
		}
	}
	n, err := h.svc.DeleteRuns(c.Request.Context(), actorFrom(c), body.IDs)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]int{"deleted": n}, nil
}

func (h *api) getRun(c *gin.Context) (int, any, error) {
	id, err := runParam(c)
	if err != nil {
		return 0, nil, err
	}
	run, err := h.svc.GetRun(c.Request.Context(), actorFrom(c), id)
	return http.StatusOK, run, err
}

func (h *api) runMetrics(c *gin.Context) (int, any, error) {
	id, err := runParam(c)
	if err != nil {
		return 0, nil, err
	}
	m, err := h.svc.RunMetrics(c.Request.Context(), actorFrom(c), id)
	return http.StatusOK, list(m), err
}

func (h *api) runLogs(c *gin.Context) (int, any, error) {
	id, err := runParam(c)
	if err != nil {
		return 0, nil, err
	}
	after, ok := queryInt(c, "after")
	if !ok {
		return 0, nil, handledError{}
	}
	limit, ok := queryInt(c, "limit")
	if !ok {
		return 0, nil, handledError{}
	}
	logs, err := h.svc.RunLogs(c.Request.Context(), actorFrom(c), id, uint32(min(after, 1<<31)), limit) //nolint:gosec // clamped
	return http.StatusOK, list(logs), err
}

func (h *api) abortRun(c *gin.Context) (int, any, error) {
	id, err := runParam(c)
	if err != nil {
		return 0, nil, err
	}
	run, err := h.svc.AbortRun(c.Request.Context(), actorFrom(c), id)
	return http.StatusAccepted, run, err
}

// originHosts converts allowed CORS origins into websocket origin patterns.
func originHosts(origins []string) []string {
	out := make([]string, 0, len(origins))
	for _, o := range origins {
		if u, err := url.Parse(o); err == nil && u.Host != "" {
			out = append(out, u.Host)
		}
	}
	return out
}

// streamRun upgrades to a WebSocket and streams a run: the current status,
// the stored history (per-second metrics, or the steps of a flow run), then
// live events until the run finishes.
// Messages are JSON RunEvents.
func (h *api) streamRun(c *gin.Context) {
	id, err := runParam(c)
	if err != nil {
		return
	}
	if h.events == nil {
		writeError(c, http.StatusServiceUnavailable, "unavailable", "live streaming is not configured")
		return
	}
	ctx := c.Request.Context()
	a := actorFrom(c)
	if _, err := h.svc.GetRun(ctx, a, id); err != nil { // 404 before upgrading
		respondError(c, h.logger, err)
		return
	}
	// The HTTP server's read/write timeouts would otherwise kill the socket.
	rc := http.NewResponseController(c.Writer)
	_ = rc.SetWriteDeadline(time.Time{})
	_ = rc.SetReadDeadline(time.Time{})

	conn, err := websocket.Accept(c.Writer, c.Request, &websocket.AcceptOptions{OriginPatterns: h.wsOrigins})
	if err != nil {
		return // Accept already wrote the HTTP error
	}
	defer func() { _ = conn.CloseNow() }()
	ctx = conn.CloseRead(ctx) // we never read; this handles pings and client close

	// Subscribe before reading history so no event falls in between.
	sub, err := h.events.Subscribe(ctx, id)
	if err != nil {
		_ = conn.Close(websocket.StatusInternalError, "subscribe failed")
		return
	}
	defer func() { _ = sub.Close() }()

	send := func(ev domain.RunEvent) bool {
		b, err := json.Marshal(ev)
		if err != nil {
			return false
		}
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return conn.Write(wctx, websocket.MessageText, b) == nil
	}

	run, err := h.svc.GetRun(ctx, a, id)
	if err != nil {
		_ = conn.Close(websocket.StatusInternalError, "run unavailable")
		return
	}
	if !send(domain.RunEvent{Type: "status", Run: &run}) {
		return
	}
	history, err := h.svc.RunMetrics(ctx, a, id)
	if err == nil && len(history) > 0 && !send(domain.RunEvent{Type: "metrics", Samples: history}) {
		return
	}
	// Step events carry a step's whole current state, so one that arrives twice
	// (in this list and live) does no harm.
	if run.Kind == domain.RunKindFlow {
		steps, err := h.svc.RunSteps(ctx, a, id)
		if err == nil && !send(domain.RunEvent{Type: "steps", Steps: steps}) {
			return
		}
	}
	var lastT int64 = -1
	if n := len(history); n > 0 {
		lastT = int64(history[n-1].T)
	}
	if run.Status.Terminal() {
		_ = conn.Close(websocket.StatusNormalClosure, "run finished")
		return
	}

	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				return
			}
		case ev, ok := <-sub.C:
			if !ok {
				return
			}
			if ev.Type == "metrics" { // drop samples already sent as history
				fresh := ev.Samples[:0:0]
				for _, s := range ev.Samples {
					if int64(s.T) > lastT {
						fresh = append(fresh, s)
						lastT = int64(s.T)
					}
				}
				if len(fresh) == 0 {
					continue
				}
				ev.Samples = fresh
			}
			if !send(ev) {
				return
			}
			if ev.Type == "status" && ev.Run != nil && ev.Run.Status.Terminal() {
				// Send the final detail (with summary) and close.
				if final, err := h.svc.GetRun(ctx, a, id); err == nil {
					if steps, err := h.svc.RunSteps(ctx, a, id); err == nil && final.Kind == domain.RunKindFlow {
						send(domain.RunEvent{Type: "steps", Steps: steps})
					}
					send(domain.RunEvent{Type: "status", Run: &final})
				}
				_ = conn.Close(websocket.StatusNormalClosure, "run finished")
				return
			}
		}
	}
}
