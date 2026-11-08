package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// wsRequest creates a WebSocket request against the testbed (its ws:// address).
func (e *env) wsRequest(f fixture, name, path string, steps []map[string]any, auth uint64, mode string, hold map[string]any) uint64 {
	e.t.Helper()
	ws := map[string]any{"subprotocols": []string{}, "sessionMode": mode, "steps": steps}
	if hold != nil {
		ws["hold"] = hold
	}
	body := map[string]any{
		"collectionId": f.colID, "name": name, "protocol": "websocket", "method": "GET",
		"url": strings.Replace(e.testbed, "http", "ws", 1) + path, "ws": ws,
	}
	if auth != 0 {
		body["authMode"], body["authProfileId"] = "profile", auth
	} else {
		body["authMode"] = "none"
	}
	var r domain.Request
	e.must(http.StatusCreated, "alice", http.MethodPost, f.ws+"/requests", body, &r)
	return r.ID
}

func TestWebSocketSendSteps(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	echo := e.wsRequest(f, "echo", "/ws/echo", []map[string]any{
		{"type": "send", "payloadType": "text", "payload": "ping-1"},
		{"type": "expect", "match": map[string]any{"type": "contains", "value": "ping-1"}, "timeoutMs": 3000},
		{"type": "close"},
	}, 0, "steps", nil)

	t.Run("send runs the steps and shows what was received", func(t *testing.T) {
		res := e.send(f, echo)
		if res.Error != "" || res.Response == nil || res.Response.Status != 101 || !strings.Contains(res.Response.Body, "ping-1") || !checksPassed(res) {
			t.Fatalf("send = %+v checks %+v error %q", res.Response, res.Checks, res.Error)
		}
		if res.Request == nil || res.Request.Method != "GET" {
			t.Errorf("request = %+v", res.Request)
		}
	})

	t.Run("a bearer profile authenticates the handshake", func(t *testing.T) {
		id := e.wsRequest(f, "auth header", "/ws/auth", []map[string]any{
			{"type": "expect", "match": map[string]any{"type": "contains", "value": `"via":"header"`}, "timeoutMs": 3000},
			{"type": "close"},
		}, f.bearer, "steps", nil)
		res := e.send(f, id)
		if res.Response == nil || res.Response.Status != 101 || !checksPassed(res) {
			t.Errorf("send = %+v checks %+v", res.Response, res.Checks)
		}
	})

	t.Run("an api key in the query string authenticates the handshake", func(t *testing.T) {
		key := e.profile(f, map[string]any{"name": "ws key", "type": "api_key",
			"config": map[string]any{"in": "query", "name": "token"}, "secrets": map[string]any{"value": "testbed-token"}})
		id := e.wsRequest(f, "auth query", "/ws/auth", []map[string]any{
			{"type": "expect", "match": map[string]any{"type": "contains", "value": `"via":"query"`}, "timeoutMs": 3000},
			{"type": "close"},
		}, key, "steps", nil)
		res := e.send(f, id)
		if res.Response == nil || !checksPassed(res) {
			t.Errorf("send = %+v checks %+v", res.Response, res.Checks)
		}
	})

	t.Run("a refused handshake fails the connection check", func(t *testing.T) {
		id := e.wsRequest(f, "auth missing", "/ws/auth", []map[string]any{{"type": "close"}}, 0, "steps", nil)
		res := e.send(f, id)
		if checksPassed(res) || res.Response != nil && res.Response.Status == 101 {
			t.Errorf("a connection without credentials must fail: %+v checks %+v", res.Response, res.Checks)
		}
	})

	t.Run("dry runs are not available for WebSocket yet", func(t *testing.T) {
		r := e.do("alice", http.MethodPost, fmt.Sprintf("%s/requests/%d/script/dry-run", f.ws, echo), map[string]any{"environmentId": f.envID})
		if r.code != http.StatusBadRequest {
			t.Errorf("= %d %s", r.code, r.body)
		}
	})
}

func TestWebSocketLoad(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()

	t.Run("expected messages pass and their latency is recorded", func(t *testing.T) {
		ticker := e.wsRequest(f, "ticker", "/ws/ticker?everyMs=50&count=5", []map[string]any{
			{"type": "expect", "match": map[string]any{"type": "contains", "value": `"seq":1`}, "timeoutMs": 3000},
			{"type": "expect", "match": map[string]any{"type": "contains", "value": `"seq":5`}, "timeoutMs": 3000},
			{"type": "close"},
		}, 0, "steps", nil)
		run := e.runLoad(f, ticker, 2, 3, allOK,
			map[string]any{"metric": "ws_expect_latency_ms", "stat": "p(95)", "op": "<", "value": 5000})
		requireRunPassed(t, run)
		var found bool
		for _, c := range run.Summary.Checks {
			found = found || (strings.HasPrefix(c.Name, "expect #1") && c.Passes > 0 && c.Fails == 0)
		}
		if !found {
			t.Errorf("expect checks missing from the summary: %+v", run.Summary.Checks)
		}
	})

	t.Run("an expected message that never arrives fails the run", func(t *testing.T) {
		never := e.wsRequest(f, "never", "/ws/ticker?everyMs=20&count=1", []map[string]any{
			{"type": "expect", "match": map[string]any{"type": "contains", "value": "nothing-like-this"}, "timeoutMs": 300},
			{"type": "close"},
		}, 0, "steps", nil)
		if run := e.runLoad(f, never, 1, 2, allOK); run.Status != domain.RunFailed {
			t.Errorf("status = %s, want failed", run.Status)
		}
	})

	t.Run("hold keeps the connection open and sends on an interval", func(t *testing.T) {
		hold := e.wsRequest(f, "hold", "/ws/echo", nil, 0, "hold",
			map[string]any{"seconds": 2, "everyMs": 200, "payloadType": "text", "payload": "tick"})
		requireRunPassed(t, e.runLoad(f, hold, 1, 2))
	})
}

// requireRunPassed is requirePassed for WebSocket runs, which send no HTTP requests.
func requireRunPassed(t *testing.T, run domain.Run) {
	t.Helper()
	if run.Status != domain.RunPassed || run.Summary == nil {
		t.Fatalf("run %s: status %s error %q", run.ID, run.Status, run.Error)
	}
}
