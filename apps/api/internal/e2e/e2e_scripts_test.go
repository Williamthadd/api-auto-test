package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// beforeRequest generates a different body on every iteration; the testbed's
// request log proves what was actually sent.
func TestHooksBeforeRequestPerIteration(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	reqID := e.newRequest(f, map[string]any{"name": "hooks body", "hooksScript": `export function beforeRequest(ctx) {
  return {
    body: { id: ctx.helpers.uuid(), n: ctx.helpers.randomInt(1, 1000000), vu: ctx.vu, iter: ctx.iter },
    headers: { 'X-Trace-Id': ctx.helpers.uuid() },
    query: { page: String(ctx.iter % 5) },
  };
}
`})
	run := e.runLoad(f, reqID, 2, 3, allOK, noFailures)
	requirePassed(t, run)

	entries := e.testbedLog("/echo")
	if len(entries) < 10 {
		t.Fatalf("only %d requests reached the testbed", len(entries))
	}
	seenIDs, pages := map[string]bool{}, map[string]bool{}
	for _, r := range entries {
		b := echoed[struct{ ID string }](t, r)
		if b.ID == "" || seenIDs[b.ID] {
			t.Fatalf("body %q repeats or has no id", r.Body)
		}
		seenIDs[b.ID] = true
		for _, kv := range strings.Split(r.Query, "&") {
			if v, ok := strings.CutPrefix(kv, "page="); ok {
				pages[v] = true
			}
		}
	}
	if len(pages) < 3 {
		t.Errorf("the page query override took %d values, want several: %v", len(pages), pages)
	}
	if int(run.Summary.ScriptErrors) != 0 {
		t.Errorf("script errors = %d", run.Summary.ScriptErrors)
	}
}

func TestHooksSetupAndAfterResponse(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	reqID := e.newRequest(f, map[string]any{"name": "hooks chain", "hooksScript": `export function setup(ctx) {
  return { run: ctx.helpers.uuid() };
}
export function beforeRequest(ctx) {
  return { headers: { 'X-Run': ctx.setupData.run }, body: { seen: ctx.vars.last || 'none' } };
}
export function afterResponse(ctx, res) {
  const j = res.json();
  ctx.setVar('last', j.method);
  ctx.check('echo has method', () => j.method === 'POST');
  ctx.log('iteration', ctx.iter, 'status', res.status);
}
`})

	t.Run("send shows the hook's effect", func(t *testing.T) {
		res := e.send(f, reqID)
		if res.Error != "" || res.Response == nil || res.Response.Status != 200 {
			t.Fatalf("send = %+v error %q", res.Response, res.Error)
		}
		if run := res.Request.Headers["X-Run"]; len(run) != 1 || len(run[0]) != 36 {
			t.Errorf("X-Run header from setupData = %v", run)
		}
		if !strings.Contains(res.Request.Body, `"seen":"none"`) {
			t.Errorf("first iteration body = %s", res.Request.Body)
		}
		var named bool
		for _, c := range res.Checks {
			named = named || (c.Name == "echo has method" && c.Passed)
		}
		if !named {
			t.Errorf("the hook's check is missing: %+v", res.Checks)
		}
		if !slices.ContainsFunc(res.Logs, func(l string) bool { return strings.Contains(l, "iteration 0 status 200") }) {
			t.Errorf("script log not captured: %v", res.Logs)
		}
	})

	t.Run("variables set in afterResponse reach later iterations of the same VU", func(t *testing.T) {
		const vus = 2
		run := e.runLoad(f, reqID, vus, 3, allOK, noFailures)
		requirePassed(t, run)
		var none, post int
		for _, r := range e.testbedLog("/echo") {
			switch {
			case strings.Contains(r.Body, `"seen":"none"`):
				none++
			case strings.Contains(r.Body, `"seen":"POST"`):
				post++
			}
		}
		// Each VU sees "none" exactly once (its first iteration); everything later carries the variable.
		if none < vus || none > vus+vus || post < 10 {
			t.Errorf("seen none=%d post=%d", none, post)
		}
		found := false
		for _, c := range run.Summary.Checks {
			if c.Name == "echo has method" {
				found = c.Passes > 0 && c.Fails == 0
			}
		}
		if !found {
			t.Errorf("hook check not in the run summary: %+v", run.Summary.Checks)
		}
		// The script's log lines are stored with the run, bounded.
		var logs struct{ Items []domain.RunLog }
		e.must(http.StatusOK, "alice", http.MethodGet, f.ws+"/runs/"+run.ID+"/logs?limit=50", nil, &logs)
		if len(logs.Items) == 0 || !strings.Contains(logs.Items[0].Message, "status 200") {
			t.Errorf("run logs = %+v", logs.Items)
		}
	})
}

func TestDatasetStrategies(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	ds := e.uploadDataset(f, "numbers", "numbers.json", `[{"n":1},{"n":2},{"n":3},{"n":4},{"n":5}]`)
	reqID := e.newRequest(f, map[string]any{"name": "dataset", "bodyType": "json", "body": `{"n":{{$data.n}}}`})

	ns := func() []int {
		var out []int
		for _, r := range e.testbedLog("/echo") {
			out = append(out, echoed[struct{ N int }](t, r).N)
		}
		return out
	}
	use := func(strategy, onExhausted string) map[string]any {
		m := map[string]any{"datasetId": ds, "datasetStrategy": strategy}
		if onExhausted != "" {
			m["datasetOnExhausted"] = onExhausted
		}
		return m
	}

	t.Run("sequential walks the rows in order and wraps", func(t *testing.T) {
		requirePassed(t, e.runWith(f, reqID, 1, 3, use("sequential", ""), allOK))
		got := ns()
		if len(got) < 10 || !slices.Equal(got[:10], []int{1, 2, 3, 4, 5, 1, 2, 3, 4, 5}) {
			t.Errorf("rows used: %v", got)
		}
	})

	t.Run("per-vu gives each VU its own row", func(t *testing.T) {
		before := len(ns())
		requirePassed(t, e.runWith(f, reqID, 3, 3, use("per-vu", ""), allOK))
		seen := map[int]int{}
		for _, n := range ns()[before:] {
			seen[n]++
		}
		if len(seen) != 3 || seen[1] == 0 || seen[2] == 0 || seen[3] == 0 || seen[4] != 0 || seen[5] != 0 {
			t.Errorf("rows used per VU: %v", seen)
		}
	})

	t.Run("random uses the whole dataset", func(t *testing.T) {
		before := len(ns())
		requirePassed(t, e.runWith(f, reqID, 2, 4, use("random", ""), allOK))
		seen := map[int]bool{}
		for _, n := range ns()[before:] {
			seen[n] = true
		}
		if len(seen) != 5 {
			t.Errorf("rows used: %v", seen)
		}
	})

	t.Run("unique-once with stop uses every row once and then sends nothing", func(t *testing.T) {
		before := len(ns())
		run := e.runWith(f, reqID, 1, 4, use("unique-once", "stop"), allOK)
		requirePassed(t, run)
		got := ns()[before:]
		if !slices.Equal(got, []int{1, 2, 3, 4, 5}) {
			t.Errorf("rows used: %v", got)
		}
		var logs struct{ Items []domain.RunLog }
		e.must(http.StatusOK, "alice", http.MethodGet, f.ws+"/runs/"+run.ID+"/logs", nil, &logs)
		if !slices.ContainsFunc(logs.Items, func(l domain.RunLog) bool { return strings.Contains(l.Message, "dataset exhausted") }) {
			t.Errorf("no exhaustion note in the logs: %+v", logs.Items)
		}
	})

	t.Run("unique-once with wrap starts over", func(t *testing.T) {
		before := len(ns())
		requirePassed(t, e.runWith(f, reqID, 1, 3, use("unique-once", "wrap"), allOK))
		got := ns()[before:]
		if len(got) < 8 || !slices.Equal(got[:7], []int{1, 2, 3, 4, 5, 1, 2}) {
			t.Errorf("rows used: %v", got)
		}
	})
}

// Per-VU login: every VU logs in as the account in its own dataset row.
func TestDatasetDrivenPerVULogin(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	ds := e.uploadDataset(f, "accounts", "accounts.csv", "username,password\nalice,alice-pw-1\nbob,bob-pw-2\ncarol,carol-pw-3\n")
	p := e.profile(f, map[string]any{"name": "Per-VU login", "type": "login_flow", "config": map[string]any{
		"request": map[string]any{"method": "POST", "url": "{{baseUrl}}/login?variant=json", "headers": []map[string]any{}, "bodyType": "json",
			"body": `{"username":"{{$data.username}}","password":"{{$data.password}}"}`},
		"extract": map[string]any{"from": "json", "path": "$.token"}, "apply": map[string]any{"as": "bearer"}, "scope": "per-vu",
	}})
	reqID := f.request("session", "GET", "/session/protected", p, okStatusOnly)
	use := map[string]any{"datasetId": ds, "datasetStrategy": "per-vu"}

	t.Run("send shows the exchange without credentials", func(t *testing.T) {
		var res domain.DebugResult
		e.must(http.StatusOK, "alice", http.MethodPost, fmt.Sprintf("%s/requests/%d/send", f.ws, reqID),
			map[string]any{"environmentId": f.envID, "datasetId": ds, "datasetStrategy": "per-vu"}, &res)
		if res.Error != "" || res.Response == nil || res.Response.Status != 200 || !strings.Contains(res.Response.Body, `"user":"alice"`) {
			t.Fatalf("send = %+v error %q", res.Response, res.Error)
		}
		// The password column is credential-like, so its values are masked like secrets.
		assertClean(t, res, "alice-pw-1", "bob-pw-2", "carol-pw-3", "sess_")
	})

	t.Run("each VU is a different account", func(t *testing.T) {
		var run domain.Run
		d := e.delta(func() { run = e.runWith(f, reqID, 3, 4, use, allOK, noFailures) })
		requirePassed(t, run)
		for _, u := range []string{"alice", "bob", "carol"} {
			if d.Login.LoginsByUser[u] != 1 || d.Login.ProtectedByUser[u] == 0 {
				t.Errorf("%s: logins %d, protected requests %d", u, d.Login.LoginsByUser[u], d.Login.ProtectedByUser[u])
			}
		}
		if d.Login.Logins != 3 || d.Login.LoginFailures != 0 || run.Summary.FailedRequests != 0 {
			t.Errorf("logins %d, failures %d, failed requests %d", d.Login.Logins, d.Login.LoginFailures, run.Summary.FailedRequests)
		}
		// The snapshot records the dataset, never its content.
		var got domain.Run
		e.must(http.StatusOK, "alice", http.MethodGet, f.ws+"/runs/"+run.ID, nil, &got)
		assertClean(t, got, "alice-pw-1", "bob-pw-2", "carol-pw-3")
	})

	t.Run("a dataset from another workspace is refused", func(t *testing.T) {
		r := e.do("alice", http.MethodPost, f.ws+"/runs", map[string]any{"requestId": reqID, "environmentId": f.envID, "load": load(1, 1), "datasetId": 99999})
		if r.code != http.StatusBadRequest || !strings.Contains(string(r.body), "dataset not found") {
			t.Errorf("= %d %s", r.code, r.body)
		}
	})
}

func TestDryRun(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	reqID := e.newRequest(f, map[string]any{"name": "dry"})
	script := `export function beforeRequest(ctx) {
  ctx.log('building iteration', ctx.iter);
  return { body: { n: ctx.iter * 10 }, headers: { 'X-Iter': String(ctx.iter) } };
}
`
	draft := func() map[string]any {
		return map[string]any{"name": "dry", "protocol": "rest", "method": "POST", "url": "{{baseUrl}}/echo?marker=" + e.marker,
			"queryParams": []any{}, "headers": []any{}, "cookies": []any{}, "bodyType": "none", "form": []any{}, "checks": []any{},
			"settings": map[string]any{"timeoutMs": 30000, "followRedirects": true, "maxRedirects": 10, "graphqlMethod": "POST"},
			"authMode": "none", "hooksScript": script}
	}
	dry := func(send bool) domain.DebugResult {
		var res domain.DebugResult
		e.must(http.StatusOK, "alice", http.MethodPost, fmt.Sprintf("%s/requests/%d/script/dry-run", f.ws, reqID),
			map[string]any{"environmentId": f.envID, "request": draft(), "iterations": 3, "send": send}, &res)
		return res
	}

	t.Run("without sending: the resolved requests, and nothing reaches the target", func(t *testing.T) {
		res := dry(false)
		if res.Error != "" || len(res.Iterations) != 3 {
			t.Fatalf("iterations %d error %q", len(res.Iterations), res.Error)
		}
		for i, it := range res.Iterations {
			if it.Request == nil || it.Response != nil {
				t.Fatalf("iteration %d: request %v response %v", i, it.Request, it.Response)
			}
			if want := fmt.Sprintf(`{"n":%d}`, i*10); it.Request.Body != want {
				t.Errorf("iteration %d body = %s, want %s", i, it.Request.Body, want)
			}
			if h := it.Request.Headers["X-Iter"]; len(h) != 1 || h[0] != fmt.Sprint(i) {
				t.Errorf("iteration %d X-Iter = %v", i, h)
			}
			if !slices.ContainsFunc(it.Warnings, func(w string) bool { return strings.Contains(w, "not sent") }) {
				t.Errorf("iteration %d does not say it was not sent: %v", i, it.Warnings)
			}
		}
		if !slices.ContainsFunc(res.Logs, func(l string) bool { return strings.Contains(l, "building iteration 2") }) {
			t.Errorf("script logs: %v", res.Logs)
		}
		if n := len(e.testbedLog("/echo")); n != 0 {
			t.Errorf("a dry run without send reached the target %d times", n)
		}
	})

	t.Run("with send: every iteration hits the target and shows its response", func(t *testing.T) {
		res := dry(true)
		if res.Error != "" || len(res.Iterations) != 3 {
			t.Fatalf("iterations %d error %q", len(res.Iterations), res.Error)
		}
		for i, it := range res.Iterations {
			if it.Response == nil || it.Response.Status != 200 {
				t.Errorf("iteration %d response = %+v", i, it.Response)
				continue
			}
			var echo struct{ Body string }
			if err := json.Unmarshal([]byte(it.Response.Body), &echo); err != nil || echo.Body != fmt.Sprintf(`{"n":%d}`, i*10) {
				t.Errorf("iteration %d: the target received %q (%v)", i, echo.Body, err)
			}
		}
		if n := len(e.testbedLog("/echo")); n != 3 {
			t.Errorf("target saw %d requests, want 3", n)
		}
	})

	t.Run("iterations are bounded", func(t *testing.T) {
		r := e.do("alice", http.MethodPost, fmt.Sprintf("%s/requests/%d/script/dry-run", f.ws, reqID), map[string]any{"iterations": 11})
		if r.code != http.StatusBadRequest {
			t.Errorf("= %d %s", r.code, r.body)
		}
	})
}

func TestScriptErrors(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	// Line 3 throws on odd iterations.
	script := "export function beforeRequest(ctx) {\n  if (ctx.iter % 2 === 1) {\n    throw new Error('boom ' + ctx.iter);\n  }\n  return {};\n}\n"
	reqID := e.newRequest(f, map[string]any{"name": "throws", "hooksScript": script})

	t.Run("send reports the error with its line number", func(t *testing.T) {
		// Iteration 0 is fine; a thrown error needs an odd iteration, so use a script that always throws.
		bad := e.newRequest(f, map[string]any{"name": "always throws", "hooksScript": "export function beforeRequest(ctx) {\n  throw new Error('always');\n}\n"})
		res := e.send(f, bad)
		if !strings.Contains(res.Error, "beforeRequest: always (hooks.js:2:") {
			t.Errorf("error = %q", res.Error)
		}
		if res.Response != nil {
			t.Errorf("a request was sent after the hook threw: %+v", res.Response)
		}
	})

	t.Run("a load run counts errors, skips those iterations and keeps going", func(t *testing.T) {
		run := e.runLoad(f, reqID, 1, 3, noFailures)
		requirePassed(t, run)
		if run.Summary.ScriptErrors == 0 {
			t.Fatalf("script errors not counted: %+v", run.Summary)
		}
		var logs struct{ Items []domain.RunLog }
		e.must(http.StatusOK, "alice", http.MethodGet, f.ws+"/runs/"+run.ID+"/logs?limit=100", nil, &logs)
		if !slices.ContainsFunc(logs.Items, func(l domain.RunLog) bool {
			return strings.Contains(l.Message, "beforeRequest: boom") && strings.Contains(l.Message, "hooks.js:3:")
		}) {
			t.Errorf("script errors are not in the run logs with a line number: %+v", logs.Items)
		}
		// Requests of the good iterations went through (about half of them).
		if run.Summary.TotalRequests == 0 {
			t.Error("no request succeeded")
		}
	})

	t.Run("script_errors can drive a threshold", func(t *testing.T) {
		run := e.runLoad(f, reqID, 1, 3, map[string]any{"metric": "script_errors", "stat": "count", "op": "<", "value": 1})
		if run.Status != domain.RunFailed || run.ExitCode == nil || *run.ExitCode != 99 {
			t.Errorf("status %s exit %v", run.Status, run.ExitCode)
		}
	})
}

func TestValidateAndRefuseScripts(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	reqID := e.newRequest(f, map[string]any{"name": "validate"})
	validate := func(script string) domain.ScriptValidation {
		var v domain.ScriptValidation
		e.must(http.StatusOK, "alice", http.MethodPost, fmt.Sprintf("%s/requests/%d/script/validate", f.ws, reqID), map[string]any{"script": script}, &v)
		return v
	}

	t.Run("a valid script", func(t *testing.T) {
		if v := validate("import { sleep } from 'k6';\nexport function beforeRequest(ctx) { return {}; }\n"); !v.Valid || len(v.Issues) != 0 {
			t.Errorf("= %+v", v)
		}
	})
	t.Run("a syntax error comes back with line and column", func(t *testing.T) {
		v := validate("export function beforeRequest(ctx) {\n  return { x: ;\n}\n")
		if v.Valid || len(v.Issues) == 0 || v.Issues[0].Line != 2 || v.Issues[0].Column != 15 {
			t.Errorf("= %+v", v)
		}
	})
	t.Run("a remote import is refused", func(t *testing.T) {
		v := validate("import x from 'https://169.254.169.254/x.js';\n")
		if v.Valid || len(v.Issues) == 0 || !strings.Contains(v.Issues[0].Message, "remote import") || v.Issues[0].Line != 1 {
			t.Errorf("= %+v", v)
		}
	})

	t.Run("send, dry run and load runs refuse a refused script before anything is queued", func(t *testing.T) {
		bad := e.newRequest(f, map[string]any{"name": "remote import", "hooksScript": "// keep the line numbers honest\nimport x from 'https://169.254.169.254/x.js';\n"})
		check := func(name string, r resp) {
			t.Helper()
			var env struct {
				Error struct {
					Code   string
					Fields []struct{ Field, Message string }
				}
			}
			_ = json.Unmarshal(r.body, &env)
			if r.code != http.StatusBadRequest || env.Error.Code != "validation_failed" || len(env.Error.Fields) == 0 ||
				env.Error.Fields[0].Field != "hooksScript" || !strings.Contains(env.Error.Fields[0].Message, "line 2:") {
				t.Errorf("%s = %d %s", name, r.code, r.body)
			}
		}
		check("send", e.do("alice", http.MethodPost, fmt.Sprintf("%s/requests/%d/send", f.ws, bad), map[string]any{"environmentId": f.envID}))
		check("dry run", e.do("alice", http.MethodPost, fmt.Sprintf("%s/requests/%d/script/dry-run", f.ws, bad), map[string]any{"environmentId": f.envID}))
		check("run", e.do("alice", http.MethodPost, f.ws+"/runs", map[string]any{"requestId": bad, "environmentId": f.envID, "load": load(1, 1)}))
	})

	t.Run("a folder's script is checked too", func(t *testing.T) {
		var folder domain.Collection
		e.must(http.StatusCreated, "alice", http.MethodPost, f.ws+"/collections", map[string]any{"name": "scripted",
			"hooksScript": "import fs from 'k6/experimental/fs';\nexport function setup() {}\n"}, &folder)
		inherits := e.newRequest(f, map[string]any{"name": "inherits", "collectionId": folder.ID})
		r := e.do("alice", http.MethodPost, fmt.Sprintf("%s/requests/%d/send", f.ws, inherits), map[string]any{"environmentId": f.envID})
		if r.code != http.StatusBadRequest || !strings.Contains(string(r.body), "not allowed") {
			t.Errorf("= %d %s", r.code, r.body)
		}
	})
}

// A folder's script applies to requests without their own; a request's own script wins.
func TestFolderScriptInheritance(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	var folder, child domain.Collection
	e.must(http.StatusCreated, "alice", http.MethodPost, f.ws+"/collections", map[string]any{"name": "scripted",
		"hooksScript": "export function beforeRequest(ctx) { return { body: { from: 'folder' } }; }\n"}, &folder)
	e.must(http.StatusCreated, "alice", http.MethodPost, f.ws+"/collections", map[string]any{"name": "nested", "parentId": folder.ID}, &child)
	inherits := e.newRequest(f, map[string]any{"name": "inherits", "collectionId": child.ID})
	own := e.newRequest(f, map[string]any{"name": "own", "collectionId": child.ID, "hooksScript": "export function beforeRequest(ctx) { return { body: { from: 'request' } }; }\n"})

	if res := e.send(f, inherits); !strings.Contains(res.Request.Body, `"from":"folder"`) {
		t.Errorf("inherited script not applied: %q", res.Request.Body)
	}
	if res := e.send(f, own); !strings.Contains(res.Request.Body, `"from":"request"`) {
		t.Errorf("the request's own script must win: %q", res.Request.Body)
	}
}

// A hook may not move the load to a host outside the workspace allowlist.
func TestHookCannotLeaveTheAllowlist(t *testing.T) {
	e := setup(t, options{allowPrivate: true, requireAllowlist: true})
	f := e.fixture()
	var entry domain.AllowlistEntry
	e.must(http.StatusCreated, "alice", http.MethodPost, f.ws+"/allowlist", map[string]any{"host": "127.0.0.1", "verifyMethod": "dns_txt"}, &entry)
	e.must(http.StatusOK, "admin1", http.MethodPost, fmt.Sprintf("/admin/workspaces/%d/allowlist/%d/verify", f.wsID, entry.ID), nil, nil)

	elsewhere := strings.Replace(e.testbed, "127.0.0.1", "localhost", 1) + "/echo?marker=" + e.marker
	moved := e.newRequest(f, map[string]any{"name": "moved", "hooksScript": fmt.Sprintf("export function beforeRequest(ctx) { return { url: %q }; }\n", elsewhere)})
	stays := e.newRequest(f, map[string]any{"name": "stays", "hooksScript": "export function beforeRequest(ctx) { return { query: { extra: '1' } }; }\n"})

	res := e.send(f, moved)
	if !strings.Contains(res.Error, `host "localhost" is not on this workspace's allowlist`) || res.Response != nil {
		t.Errorf("moved: error %q response %+v", res.Error, res.Response)
	}
	if n := len(e.testbedLog("/echo")); n != 0 {
		t.Errorf("the refused request reached the target %d times", n)
	}
	if res := e.send(f, stays); res.Error != "" || res.Response == nil || res.Response.Status != 200 {
		t.Errorf("a hook that keeps the host must work: error %q response %+v", res.Error, res.Response)
	}
}

// User scripts get neither open() nor require(), however they reach for them.
func TestScriptSandbox(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	tests := []struct {
		name, script, want string
	}{
		{"open at start-up", "const hosts = open('/etc/hosts');\nexport function setup() { return hosts.length; }\n", "open() is not available in scripts"},
		{"open through globalThis", "export function beforeRequest(ctx) { return { body: globalThis.open('/etc/hosts') }; }\n", "open() is not available in scripts"},
		{"require hidden from the parser", "export function beforeRequest(ctx) { const r = globalThis['req' + 'uire']; r('https://127.0.0.1:1/x.js'); return {}; }\n", "require() is not available in scripts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reqID := e.newRequest(f, map[string]any{"name": tt.name, "hooksScript": tt.script})
			res := e.send(f, reqID)
			text := res.Error
			if !strings.Contains(text, tt.want) {
				t.Errorf("error = %q, want it to contain %q (status %s)", text, tt.want, res.Status)
			}
			if res.Response != nil {
				t.Errorf("a request was sent: %+v", res.Response)
			}
			assertClean(t, res, "localhost") // nothing from /etc/hosts
		})
	}
}
