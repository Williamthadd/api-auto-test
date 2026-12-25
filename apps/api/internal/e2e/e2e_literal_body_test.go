package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// A body made from a file is data. Template syntax in it must reach the target as
// text: otherwise a cell containing {{echoSecret}} would send the real secret.
func TestLiteralBodyIsNotResolved(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	reqID := e.newRequest(f, map[string]any{"name": "import", "method": "POST"})
	path := fmt.Sprintf("%s/requests/%d/send", f.ws, reqID)

	const body = `{"note":"{{echoSecret}} {{$uuid}} {{nope}}","id":12345678901234567890}`
	spec := func(over map[string]any) map[string]any {
		s := map[string]any{
			"name": "import", "method": "PUT", "url": "{{baseUrl}}/echo", "bodyType": "json", "body": body, "authMode": "none",
			"headers":    []map[string]any{{"key": "X-Secret", "value": "{{echoSecret}}", "enabled": true}},
			"fileScript": map[string]any{"language": "python", "source": "FILE_SCRIPT_MARKER = 1"},
		}
		for k, v := range over {
			s[k] = v
		}
		return s
	}

	var res domain.DebugResult
	e.must(http.StatusOK, "alice", http.MethodPost, path, map[string]any{"environmentId": f.envID, "literalBody": true, "request": spec(nil)}, &res)
	if res.Response == nil || res.Response.Status != 200 || res.Request.Method != "PUT" {
		t.Fatalf("send = %+v / %+v", res, res.Response)
	}
	if res.Request.Body != body {
		t.Errorf("sent body = %s\nwant        %s", res.Request.Body, body)
	}
	if ct := res.Request.Headers["Content-Type"]; len(ct) != 1 || !strings.HasPrefix(ct[0], "application/json") {
		t.Errorf("Content-Type = %v", ct)
	}
	// Only the body is literal: headers and the URL still use the environment.
	if !strings.Contains(res.Response.Body, `"X-Secret":["***"]`) || !strings.Contains(res.Response.Body, `{{echoSecret}}`) {
		t.Errorf("echo = %s", res.Response.Body)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("text in the body was reported as an unknown variable: %v", res.Warnings)
	}

	// Without the option the same body is resolved, as before.
	e.must(http.StatusOK, "alice", http.MethodPost, path, map[string]any{"environmentId": f.envID, "request": spec(nil)}, &res)
	if strings.Contains(res.Request.Body, "{{echoSecret}}") || !strings.Contains(res.Request.Body, "***") {
		t.Errorf("template not resolved: %s", res.Request.Body)
	}

	// The script stays in the browser: no run carries it.
	var page struct{ Items []domain.Run }
	e.must(http.StatusOK, "alice", http.MethodGet, f.ws+"/runs?kind=debug", nil, &page)
	if len(page.Items) != 2 {
		t.Fatalf("debug runs = %d", len(page.Items))
	}
	for _, run := range page.Items {
		r := e.do("alice", http.MethodGet, f.ws+"/runs/"+run.ID, nil)
		if r.code != http.StatusOK || strings.Contains(string(r.body), "FILE_SCRIPT_MARKER") {
			t.Errorf("run %s = %d %s", run.ID, r.code, r.body)
		}
	}

	for _, over := range []map[string]any{
		{"bodyType": "none", "body": nil},
		{"bodyType": "form_urlencoded", "body": nil, "form": []map[string]any{{"key": "a", "value": "b", "enabled": true}}},
	} {
		r := e.do("alice", http.MethodPost, path, map[string]any{"environmentId": f.envID, "literalBody": true, "request": spec(over)})
		if r.code != http.StatusBadRequest || !strings.Contains(string(r.body), "literalBody") {
			t.Errorf("%v = %d %s", over["bodyType"], r.code, r.body)
		}
	}
}
