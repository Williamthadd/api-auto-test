package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

type flowFixture struct {
	e *env
	f fixture
}

func box(id string, requestID uint64, x int, extra map[string]any) map[string]any {
	n := map[string]any{"id": id, "requestId": requestID, "x": x, "y": 0}
	for k, v := range extra {
		n[k] = v
	}
	return n
}

func line(source, target string, mappings ...map[string]any) map[string]any {
	if mappings == nil {
		mappings = []map[string]any{}
	}
	return map[string]any{"id": source + "-" + target, "source": source, "target": target, "mappings": mappings}
}

// pass is a mapping such as pass("body:$.id", "query:case").
func pass(from, to string) map[string]any {
	src, path, _ := strings.Cut(from, ":")
	dst, name, _ := strings.Cut(to, ":")
	return map[string]any{"from": src, "path": path, "to": dst, "name": name}
}

// start saves and starts a flow.
func (ff flowFixture) start(name string, nodes, edges []map[string]any) domain.Run {
	ff.e.t.Helper()
	if edges == nil {
		edges = []map[string]any{}
	}
	var flow domain.Flow
	ff.e.must(http.StatusCreated, "alice", http.MethodPost, ff.f.ws+"/flows", map[string]any{"name": name, "nodes": nodes, "edges": edges}, &flow)
	var run domain.Run
	ff.e.must(http.StatusAccepted, "alice", http.MethodPost, fmt.Sprintf("%s/flows/%d/run", ff.f.ws, flow.ID), map[string]any{"environmentId": ff.f.envID}, &run)
	return run
}

func (ff flowFixture) run(name string, nodes, edges []map[string]any) (domain.Run, []domain.RunStep) {
	ff.e.t.Helper()
	run := ff.e.waitRun(ff.f.ws, ff.start(name, nodes, edges).ID, 60*time.Second)
	return run, ff.steps(run.ID)
}

func (ff flowFixture) steps(runID string) []domain.RunStep {
	ff.e.t.Helper()
	var l struct{ Items []domain.RunStep }
	ff.e.must(http.StatusOK, "alice", http.MethodGet, ff.f.ws+"/runs/"+runID+"/steps", nil, &l)
	return l.Items
}

func (ff flowFixture) detail(runID, node string) domain.RunStepDetail {
	ff.e.t.Helper()
	var d domain.RunStepDetail
	ff.e.must(http.StatusOK, "alice", http.MethodGet, ff.f.ws+"/runs/"+runID+"/steps/"+node, nil, &d)
	return d
}

func (ff flowFixture) logs(runID string) []domain.RunLog {
	ff.e.t.Helper()
	var l struct{ Items []domain.RunLog }
	ff.e.must(http.StatusOK, "alice", http.MethodGet, ff.f.ws+"/runs/"+runID+"/logs", nil, &l)
	return l.Items
}

func statuses(steps []domain.RunStep) string {
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = s.NodeID + "=" + string(s.Status)
	}
	return strings.Join(out, " ")
}

// flowEcho is the testbed's /echo response.
type flowEcho struct {
	Path    string
	Query   map[string][]string
	Headers map[string][]string
	Body    string
}

func (ff flowFixture) echo(runID, node string) flowEcho {
	ff.e.t.Helper()
	d := ff.detail(runID, node)
	if d.Response == nil {
		ff.e.t.Fatalf("step %s has no response: %+v", node, d)
	}
	var out flowEcho
	if err := json.Unmarshal([]byte(d.Response.Body), &out); err != nil {
		ff.e.t.Fatalf("step %s: %v in %s", node, err, d.Response.Body)
	}
	return out
}

func newFlowFixture(t *testing.T, o options) flowFixture {
	t.Helper()
	e := setup(t, o)
	return flowFixture{e: e, f: e.fixture()}
}

// The feature in one flow: request 2 uses what request 1 answered, in every
// place a value can go, and the live stream shows the steps one after another.
func TestFlowPassesValuesBetweenRequests(t *testing.T) {
	t.Parallel()
	ff := newFlowFixture(t, options{allowPrivate: true})
	e, f := ff.e, ff.f
	create := e.newRequest(f, map[string]any{"name": "Create item", "url": "{{baseUrl}}/items", "bodyType": "json",
		// A script's body is sent as is, so the item (and the response) really contains "{{literal}}".
		"hooksScript": `export function beforeRequest() { return { body: '{"owner": "ann {{literal}}", "big": 1234567890123456789, "tags": ["a", "b"]}' }; }`,
		"checks":      []map[string]any{{"type": "status_in", "statuses": []int{201}}}})
	fetch := e.newRequest(f, map[string]any{"name": "Get item", "method": "GET", "url": "{{baseUrl}}/items/{{itemId}}"})
	echo := e.newRequest(f, map[string]any{"name": "Echo", "bodyType": "json", "body": `{"itemId": {{itemId2}}, "keep": true}`,
		"queryParams": []map[string]any{{"key": "marker", "value": e.marker, "enabled": true}, {"key": "item", "value": "{{notSetAnywhere}}", "enabled": true}},
		"headers":     []map[string]any{{"key": "X-Item", "value": "old", "enabled": true}}})
	form := e.newRequest(f, map[string]any{"name": "Form", "bodyType": "form_urlencoded",
		"form": []map[string]any{{"key": "item", "value": "old", "enabled": true, "type": "text"}, {"key": "keep", "value": "yes", "enabled": true, "type": "text"}}})
	gql := e.newRequest(f, map[string]any{"name": "GraphQL", "protocol": "graphql", "url": "{{baseUrl}}/graphql",
		"graphql": map[string]any{"query": "mutation Add($name: String!) { createItem(name: $name) { id name } }", "variables": `{"name": "old"}`}, "checks": nil})

	events := make(chan []domain.RunEvent, 1)
	run := ff.start("Values", []map[string]any{
		box("create", create, 0, nil), box("fetch", fetch, 300, nil), box("echo", echo, 600, nil), box("form", form, 900, nil), box("gql", gql, 1200, nil),
	}, []map[string]any{
		line("create", "fetch", pass("body:$.id", "variable:itemId")),
		line("create", "echo", pass("body:$.id", "query:item"), pass("header:location", "header:x-item"), pass("body:$.id", "body:itemId2"),
			pass("body:$.data.big", "body:$.nested.ids[0]"), pass("status:", "body:created.status"), pass("body:$.data.tags", "body:tags")),
		line("fetch", "echo", pass("body:$.data.owner", "body:owner")),
		line("fetch", "form", pass("body:$.id", "body:item")),
		line("create", "gql", pass("body:$.data.tags[1]", "body:name")),
		line("echo", "form"), line("form", "gql"),
	})
	go func() { events <- e.stream(f.ws, run.ID) }()
	run = e.waitRun(f.ws, run.ID, 60*time.Second)
	steps := ff.steps(run.ID)
	// "itemId2" is what the body template asks for, so it stays unresolved: the step must say so.
	if run.Status != domain.RunFailed || !strings.Contains(run.Error, "{{itemId2}} has no value") {
		t.Fatalf("run = %s %q, steps %s", run.Status, run.Error, statuses(steps))
	}
	if got := statuses(steps); got != "create=passed fetch=passed echo=failed form=skipped gql=skipped" {
		t.Fatalf("steps = %s", got)
	}
	if n := len(e.testbedLog("/echo")); n != 0 {
		t.Errorf("a request without a value was sent %d times", n)
	}
	if d := ff.detail(run.ID, "echo"); d.Request == nil || !strings.Contains(d.Request.Body, "{{itemId2}}") || d.Response != nil || len(d.Inputs) != 7 {
		t.Errorf("unsent step = %+v", d)
	}
	<-events

	// Name the right variable and everything passes.
	run = ff.start("Values 2", []map[string]any{
		box("create", create, 0, nil), box("fetch", fetch, 300, nil), box("echo", echo, 600, nil), box("form", form, 900, nil), box("gql", gql, 1200, nil),
	}, []map[string]any{
		line("create", "fetch", pass("body:$.id", "variable:itemId")),
		line("create", "echo", pass("body:$.id", "query:item"), pass("header:location", "header:x-item"), pass("body:$.id", "variable:itemId2"),
			pass("body:$.data.big", "body:$.nested.ids[0]"), pass("status:", "body:created.status"), pass("body:$.data.tags", "body:tags")),
		line("fetch", "echo", pass("body:$.data.owner", "body:owner")),
		line("fetch", "form", pass("body:$.id", "body:item")),
		line("create", "gql", pass("body:$.data.tags[1]", "body:name")),
		line("echo", "form"), line("form", "gql"),
	})
	go func() { events <- e.stream(f.ws, run.ID) }()
	run = e.waitRun(f.ws, run.ID, 60*time.Second)
	if steps = ff.steps(run.ID); run.Status != domain.RunPassed || *run.Steps != (domain.FlowRunCounts{Total: 5, Passed: 5}) {
		t.Fatalf("run = %s %q, steps %+v", run.Status, run.Error, steps)
	}
	var item struct{ ID int }
	if err := json.Unmarshal([]byte(ff.detail(run.ID, "create").Response.Body), &item); err != nil || item.ID == 0 {
		t.Fatalf("created item: %v", err)
	}
	id := fmt.Sprint(item.ID)
	got := ff.echo(run.ID, "echo")
	if !slices.Equal(got.Query["item"], []string{id}) || !slices.Equal(got.Headers["X-Item"], []string{"/items/" + id}) {
		t.Errorf("query %v, header %v, want item %s", got.Query["item"], got.Headers["X-Item"], id)
	}
	// Types survive, large numbers keep every digit, and "{{literal}}" from the
	// response is data: it is not looked up as a variable.
	want := `{"itemId":` + id + `,"keep":true,"nested":{"ids":[1234567890123456789]},"created":{"status":201},"tags":["a","b"],"owner":"ann {{literal}}"}`
	if got.Body != want {
		t.Errorf("body = %s\nwant   %s", got.Body, want)
	}
	if b := ff.echo(run.ID, "form").Body; b != "keep=yes&item="+id {
		t.Errorf("form body = %s", b)
	}
	if d := ff.detail(run.ID, "gql"); !strings.Contains(d.Response.Body, `"name":"b"`) || len(d.Checks) != 2 {
		t.Errorf("graphql = %s, checks %+v", d.Response.Body, d.Checks)
	}
	if s := steps[2]; s.HTTPStatus == nil || *s.HTTPStatus != 200 || s.Attempts != 1 || s.Name != "Echo" || s.Method != "POST" {
		t.Errorf("echo step = %+v", s)
	}

	var changes []string
	for _, ev := range <-events {
		if ev.Type == "steps" && len(ev.Steps) == 1 {
			changes = append(changes, statuses(ev.Steps))
		}
	}
	// The stream may connect after the first changes, but it never misses the last ones.
	all := []string{"create=running", "create=passed", "fetch=running", "fetch=passed", "echo=running", "echo=passed", "form=running", "form=passed", "gql=running", "gql=passed"}
	if len(changes) == 0 || !slices.Equal(changes, all[len(all)-len(changes):]) {
		t.Errorf("live changes = %v", changes)
	}
}

// Tokens travel between steps, and none of them is stored in the results.
func TestFlowKeepsCredentialsOutOfResults(t *testing.T) {
	t.Parallel()
	ff := newFlowFixture(t, options{allowPrivate: true})
	e, f := ff.e, ff.f
	login := e.newRequest(f, map[string]any{"name": "Log in", "url": "{{baseUrl}}/login", "bodyType": "json", "body": `{"username": "alice", "password": "alice-pw-1"}`,
		"hooksScript": "export function afterResponse(ctx, res) { ctx.setVar('sessionFromScript', res.json().token); ctx.log('got', res.json().token); }"})
	cookieLogin := e.newRequest(f, map[string]any{"name": "Cookie login", "url": "{{baseUrl}}/login", "bodyType": "form_urlencoded",
		"queryParams": []map[string]any{{"key": "variant", "value": "cookie", "enabled": true}, {"key": "api_key", "value": "typed-in-the-url", "enabled": true}},
		"form":        []map[string]any{{"key": "username", "value": "alice", "enabled": true, "type": "text"}, {"key": "password", "value": "alice-pw-1", "enabled": true, "type": "text"}}})
	byHeader := e.newRequest(f, map[string]any{"name": "By header", "method": "GET", "url": "{{baseUrl}}/session/protected"})
	byCookie := e.newRequest(f, map[string]any{"name": "By cookie", "method": "GET", "url": "{{baseUrl}}/session/protected"})
	echo := e.newRequest(f, map[string]any{"name": "Echo", "method": "GET", "url": "{{baseUrl}}/echo/{{pathValue}}",
		"headers": []map[string]any{{"key": "X-From-Script", "value": "{{sessionFromScript}}", "enabled": true}, {"key": "X-Secret-Var", "value": "{{echoSecret}}", "enabled": true}}})

	run, steps := ff.run("Tokens", []map[string]any{
		box("login", login, 0, nil), box("header", byHeader, 300, nil), box("echo", echo, 600, nil),
		box("cookieLogin", cookieLogin, 900, nil), box("cookie", byCookie, 1200, nil),
	}, []map[string]any{
		line("login", "header", pass("body:$.token", "header:X-Auth-Token")),
		line("login", "echo", pass("body:$.token", "variable:pathValue"), pass("body:$.token", "query:t")),
		line("header", "echo"), line("echo", "cookieLogin"), line("cookieLogin", "cookie", pass("cookie:session", "query:c")),
	})
	if run.Status != domain.RunPassed {
		t.Fatalf("run = %s %q, steps %+v", run.Status, run.Error, steps)
	}
	if b := ff.detail(run.ID, "header").Response.Body; !strings.Contains(b, `"via":"header"`) {
		t.Errorf("header step = %s", b)
	}
	// Steps share one cookie jar, as in a browser.
	if b := ff.detail(run.ID, "cookie").Response.Body; !strings.Contains(b, `"via":"cookie"`) {
		t.Errorf("cookie step = %s", b)
	}
	results := []any{run, steps, ff.logs(run.ID)}
	for _, s := range steps {
		results = append(results, ff.detail(run.ID, s.NodeID))
	}
	assertClean(t, results, "sess_", "alice-pw-1", "typed-in-the-url", "env-secret-9f3k")
	if d := ff.detail(run.ID, "login"); !strings.Contains(d.Request.Body, `"username":"alice"`) || !strings.Contains(d.Response.Body, `"token":"***"`) {
		t.Errorf("the rest of the bodies must stay readable: %s / %s", d.Request.Body, d.Response.Body)
	}
	if logs := ff.logs(run.ID); len(logs) != 1 || logs[0].Message != "got ***" {
		t.Errorf("logs = %+v", logs)
	}
}

func TestFlowFailures(t *testing.T) {
	t.Parallel()
	ff := newFlowFixture(t, options{allowPrivate: true})
	e, f := ff.e, ff.f
	ok := e.newRequest(f, map[string]any{"name": "Fine", "method": "GET"})
	bad := e.newRequest(f, map[string]any{"name": "Broken", "method": "GET", "url": "{{baseUrl}}/status/503"})
	down := e.newRequest(f, map[string]any{"name": "Unreachable", "method": "GET", "url": "http://127.0.0.1:1/"})
	boom := e.newRequest(f, map[string]any{"name": "Script", "method": "GET", "hooksScript": "// one\nexport function beforeRequest() {\n  throw new Error('boom');\n}"})

	t.Run("stop, continue, retries and disabled boxes", func(t *testing.T) {
		start := time.Now()
		run, steps := ff.run("Failures", []map[string]any{
			box("a", bad, 0, map[string]any{"onFailure": "continue", "retries": 2, "retryDelayMs": 200}),
			box("off", bad, 300, map[string]any{"disabled": true}),
			box("b", ok, 600, map[string]any{"delayMs": 300}),
			box("c", down, 900, nil),
			box("d", ok, 1200, nil),
		}, []map[string]any{line("a", "off"), line("off", "b"), line("b", "c"), line("c", "d")})
		if got := statuses(steps); run.Status != domain.RunFailed || got != "a=failed b=passed c=failed d=skipped" {
			t.Fatalf("run = %s, steps %s", run.Status, got)
		}
		if steps[0].Attempts != 3 || !strings.Contains(steps[0].Error, `check failed: "status in [200]" (HTTP 503)`) {
			t.Errorf("a = %+v", steps[0])
		}
		if n := len(e.testbedLog("/status/503")); n != 3 {
			t.Errorf("sent %d times, want 3", n)
		}
		if !strings.Contains(steps[2].Error, "the request failed: ") || steps[2].HTTPStatus == nil || *steps[2].HTTPStatus != 0 {
			t.Errorf("c = %+v", steps[2])
		}
		if *run.Steps != (domain.FlowRunCounts{Total: 4, Passed: 1, Failed: 2, Skipped: 1}) || !strings.HasPrefix(run.Error, `"Broken": `) {
			t.Errorf("run = %+v %q", run.Steps, run.Error)
		}
		if d := time.Since(start); d < 700*time.Millisecond {
			t.Errorf("delays were not kept: %s", d)
		}
	})

	t.Run("a missing value is explained and nothing is sent", func(t *testing.T) {
		before := len(e.testbedLog("/echo"))
		run, steps := ff.run("Missing", []map[string]any{box("a", ok, 0, nil), box("b", ok, 300, nil)},
			[]map[string]any{line("a", "b", pass("body:$.data[0].id", "query:caseId"))})
		if statuses(steps) != "a=passed b=failed" || run.Error != `"Fine": $.data[0].id is not in the response of "Fine" (HTTP 200)` {
			t.Errorf("run = %q, steps %s", run.Error, statuses(steps))
		}
		if n := len(e.testbedLog("/echo")) - before; n != 1 || steps[1].HTTPStatus != nil {
			t.Errorf("sent %d requests, want 1; b = %+v", n, steps[1])
		}
	})

	t.Run("a source without a response", func(t *testing.T) {
		_, steps := ff.run("No response", []map[string]any{box("a", down, 0, map[string]any{"onFailure": "continue"}), box("b", ok, 300, nil)},
			[]map[string]any{line("a", "b", pass("status:", "query:s"))})
		if !strings.Contains(steps[1].Error, `"Unreachable" got no response to take the status code from`) {
			t.Errorf("b = %+v", steps[1])
		}
	})

	t.Run("script errors name the line", func(t *testing.T) {
		_, steps := ff.run("Script error", []map[string]any{box("a", boom, 0, nil)}, nil)
		if !strings.Contains(steps[0].Error, "beforeRequest: boom (hooks.js:3:") {
			t.Errorf("a = %+v", steps[0])
		}
	})
}

// Hooks work in flows: setup once per step, variables shared with later steps,
// and what a script returns wins over a value from a line.
func TestFlowScriptsAndSharedAuth(t *testing.T) {
	t.Parallel()
	ff := newFlowFixture(t, options{allowPrivate: true})
	e, f := ff.e, ff.f
	first := e.newRequest(f, map[string]any{"name": "First", "method": "GET", "hooksScript": `
export function setup(ctx) { ctx.log('setup'); return { n: 5 }; }
export function beforeRequest(ctx) { return { query: { fromSetup: ctx.setupData.n } }; }
export function afterResponse(ctx, res) {
  ctx.check('echo answered', () => res.json().method === 'GET');
  ctx.setVar('fromFirst', res.json().query.fromSetup[0]);
}`})
	second := e.newRequest(f, map[string]any{"name": "Second", "method": "GET", "url": "{{baseUrl}}/echo/{{fromFirst}}", "hooksScript": `
export function beforeRequest(ctx) { return { query: { who: 'script', seen: ctx.vars.line } }; }`})
	run, steps := ff.run("Scripts", []map[string]any{box("a", first, 0, map[string]any{"retries": 1}), box("b", second, 300, nil)},
		[]map[string]any{line("a", "b", pass("status:", "query:who"), pass("status:", "variable:line"))})
	if run.Status != domain.RunPassed {
		t.Fatalf("run = %s %q, steps %+v", run.Status, run.Error, steps)
	}
	got := ff.echo(run.ID, "b")
	if got.Path != "/echo/5" || !slices.Equal(got.Query["who"], []string{"script"}) || !slices.Equal(got.Query["seen"], []string{"200"}) {
		t.Errorf("second request = %+v", got)
	}
	if d := ff.detail(run.ID, "a"); len(d.Checks) != 2 || d.Checks[1].Name != "echo answered" {
		t.Errorf("checks = %+v", d.Checks)
	}
	if logs := ff.logs(run.ID); len(logs) != 1 || logs[0].Message != "setup" {
		t.Errorf("logs = %+v", logs)
	}

	// Three steps with one OAuth2 profile: one token, and a revoked or stored
	// credential never shows up in the results.
	const secret = "testbed-client-secret"
	p := e.profile(f, map[string]any{"name": "OAuth", "type": "oauth2_client_credentials",
		"config": oauthConfig("testbed-client", "basic", map[string]any{"scope": "read"}), "secrets": map[string]any{"clientSecret": secret}})
	protected := f.request("Protected", "GET", "/oauth/protected", p, okStatusOnly)
	basic := f.request("Basic", "GET", "/auth/basic", f.basic, okStatusOnly)
	d := e.delta(func() {
		run, steps = ff.run("Auth", []map[string]any{box("a", protected, 0, nil), box("b", basic, 300, nil), box("c", protected, 600, nil), box("d", protected, 900, nil)}, nil)
	})
	if run.Status != domain.RunPassed || d.OAuth.TokenRequests["client_credentials"] != 1 || d.OAuth.ProtectedOK != 3 {
		t.Errorf("run = %s %q, token requests %v, protected %d", run.Status, run.Error, d.OAuth.TokenRequests, d.OAuth.ProtectedOK)
	}
	a := ff.detail(run.ID, "a")
	if len(a.Auth) != 1 || !a.Auth[0].OK {
		t.Errorf("auth steps = %+v", a.Auth)
	}
	assertClean(t, []any{run, steps, a, ff.detail(run.ID, "b"), ff.detail(run.ID, "d")}, "tb_", secret, "testbed-client:"+secret, "testpass", "testuser:testpass")
}

func TestFlowAbortAndTimeLimit(t *testing.T) {
	t.Parallel()
	ff := newFlowFixture(t, options{allowPrivate: true})
	e, f := ff.e, ff.f
	slow := e.newRequest(f, map[string]any{"name": "Slow", "method": "GET", "url": "{{baseUrl}}/slow?ms=20000"})
	fast := e.newRequest(f, map[string]any{"name": "Fast", "method": "GET"})
	nodes := []map[string]any{box("a", fast, 0, nil), box("b", slow, 300, nil), box("c", fast, 600, nil)}

	run := ff.start("Abort", nodes, nil)
	deadline := time.Now().Add(20 * time.Second)
	// The finished first step is visible while the second one is still running.
	for statuses(ff.steps(run.ID)) != "a=passed b=running c=pending" {
		if time.Now().After(deadline) {
			t.Fatalf("steps = %s", statuses(ff.steps(run.ID)))
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.must(http.StatusAccepted, "alice", http.MethodPost, f.ws+"/runs/"+run.ID+"/abort", nil, nil)
	run = e.waitRun(f.ws, run.ID, 15*time.Second)
	steps := ff.steps(run.ID)
	if run.Status != domain.RunAborted || statuses(steps) != "a=passed b=failed c=skipped" || !strings.Contains(steps[1].Error, "may have been sent") || steps[1].HTTPStatus == nil {
		t.Errorf("aborted run = %s, steps %+v", run.Status, steps)
	}

	e.must(http.StatusOK, "admin", http.MethodPut, fmt.Sprintf("/admin/workspaces/%d/quota", f.wsID),
		map[string]any{"maxVus": 10, "maxDurationSec": 2, "maxConcurrentRuns": 5, "maxRunsPerDay": 100}, nil)
	started := time.Now()
	run, steps = ff.run("Limit", nodes, nil)
	if run.Status != domain.RunError || !strings.Contains(run.Error, "time limit of 2s") || statuses(steps) != "a=passed b=failed c=skipped" {
		t.Errorf("limited run = %s %q, steps %s", run.Status, run.Error, statuses(steps))
	}
	if d := time.Since(started); d > 12*time.Second {
		t.Errorf("the flow ran for %s despite a 2 s limit", d)
	}
}

// Nothing in a flow, neither a script nor a passed value, moves a request to a
// host that is not on the allowlist.
func TestFlowStaysOnTheAllowlist(t *testing.T) {
	t.Parallel()
	ff := newFlowFixture(t, options{allowPrivate: true, requireAllowlist: true})
	e, f := ff.e, ff.f
	var entry domain.AllowlistEntry
	e.must(http.StatusCreated, "alice", http.MethodPost, f.ws+"/allowlist", map[string]any{"host": "127.0.0.1"}, &entry)
	e.must(http.StatusOK, "admin", http.MethodPost, fmt.Sprintf("/admin/workspaces/%d/allowlist/%d/verify", f.wsID, entry.ID), nil, nil)
	ok := e.newRequest(f, map[string]any{"name": "Fine", "method": "GET"})
	script := e.newRequest(f, map[string]any{"name": "Moved", "method": "GET", "hooksScript": "export function beforeRequest() { return { url: 'http://localhost:8090/echo' }; }"})
	run, steps := ff.run("Moved by a script", []map[string]any{box("a", ok, 0, nil), box("b", script, 300, nil), box("c", ok, 600, nil)},
		[]map[string]any{line("a", "b", pass("status:", "variable:baseUrl")), line("b", "c")})
	if run.Status != domain.RunFailed || statuses(steps) != "a=passed b=failed c=skipped" || !strings.Contains(steps[1].Error, "allowlist") {
		t.Errorf("run = %s, steps %+v", run.Status, steps)
	}
	run, steps = ff.run("Moved by a value", []map[string]any{box("a", ok, 0, nil), box("b", ok, 300, nil)},
		[]map[string]any{line("a", "b", pass("header:Content-Type", "variable:baseUrl"))})
	if run.Status != domain.RunFailed || !strings.Contains(steps[1].Error, "allowlist") {
		t.Errorf("run = %s, steps %+v", run.Status, steps)
	}
}
