// Package e2e runs real k6 load tests end to end: HTTP API → MySQL/Redis →
// worker → k6 → testbed. Tests skip unless k6, MySQL, Redis and the testbed
// are available (see .env.example: AAT_TEST_*).
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"

	"github.com/williamthadd/api-auto-test/apps/api/internal/authn"
	"github.com/williamthadd/api-auto-test/apps/api/internal/config"
	"github.com/williamthadd/api-auto-test/apps/api/internal/database"
	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/guard"
	"github.com/williamthadd/api-auto-test/apps/api/internal/httpapi"
	"github.com/williamthadd/api-auto-test/apps/api/internal/queue"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
	"github.com/williamthadd/api-auto-test/apps/api/internal/runner"
	"github.com/williamthadd/api-auto-test/apps/api/internal/secrets"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
	"github.com/williamthadd/api-auto-test/apps/api/internal/testutil"
	"github.com/williamthadd/api-auto-test/apps/api/internal/worker"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

type headerAuth struct{}

func (headerAuth) Authenticate(r *http.Request) (authn.Identity, error) {
	sub := r.Header.Get("X-Test-User")
	if sub == "" {
		return authn.Identity{}, domain.ErrUnauthenticated
	}
	return authn.Identity{Subject: sub, Email: sub + "@example.test", Name: sub, IsAdmin: strings.HasPrefix(sub, "admin")}, nil
}

func k6Binary(t *testing.T) string {
	t.Helper()
	for _, c := range []string{os.Getenv("AAT_TEST_K6_BIN"), "../../../../bin/k6", "k6"} {
		if c == "" {
			continue
		}
		if p, err := exec.LookPath(c); err == nil {
			abs, _ := filepath.Abs(p)
			return abs
		}
	}
	t.Skip("k6 not installed (run `make tools` or set AAT_TEST_K6_BIN)")
	return ""
}

func testbedURL(t *testing.T) string {
	t.Helper()
	u := os.Getenv("AAT_TEST_TESTBED_URL")
	if u == "" {
		t.Skip("AAT_TEST_TESTBED_URL not set (start the testbed with `make infra-up`)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u+"/healthz", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("testbed at %s unreachable: %v", u, err)
	}
	_ = res.Body.Close()
	return u
}

type env struct {
	t       *testing.T
	server  *httptest.Server
	testbed string
	marker  string // unique query marker to find this test's requests in the testbed log
}

type options struct {
	allowPrivate     bool
	workerCIDRs      []string
	requireAllowlist bool
}

// setup wires API + worker against fresh MySQL/Redis state.
func setup(t *testing.T, o options) *env {
	t.Helper()
	k6 := k6Binary(t)
	tb := testbedURL(t)
	dsn := testutil.FreshMySQL(t)
	rdb := testutil.Redis(t)

	mg, err := database.NewMigrator(dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := mg.Up(); err != nil {
		t.Fatal(err)
	}
	_ = mg.Close()
	db, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	prefix := "aat:test:" + testutil.RandomSuffix(t) + ":"
	t.Cleanup(func() {
		keys, _ := rdb.Keys(context.Background(), prefix+"*").Result()
		if len(keys) > 0 {
			_ = rdb.Del(context.Background(), keys...).Err()
		}
	})
	q := queue.NewQueue(rdb, prefix)
	kr, err := secrets.NewKeyring(1, map[uint16][]byte{1: bytes.Repeat([]byte("e"), 32)})
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	limits := domain.DefaultLimits()

	g, err := guard.New(o.allowPrivate, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := service.New(repository.NewStore(db), kr, limits, logger)
	svc.EnableRuns(q, g, service.RunPolicy{DebugTimeout: 20 * time.Second, RequireAllowlist: o.requireAllowlist})

	cfg := config.Config{Env: config.EnvDevelopment, MaxRequestBodyBytes: 1 << 20, RateLimitRPS: 10_000, RateLimitBurst: 10_000}
	srv := httptest.NewServer(httpapi.NewRouter(httpapi.Deps{Config: cfg, Logger: logger, Service: svc, Authenticator: headerAuth{}, Events: q}))
	t.Cleanup(srv.Close)

	engineDir, _ := filepath.Abs("../../../../k6/engine")
	w := worker.New(worker.Config{
		ID: "e2e-" + testutil.RandomSuffix(t), LoadSlots: 4, DebugSlots: 2, FlowSlots: 2, WorkDir: t.TempDir(), EngineDir: engineDir,
		BlockedCIDRs: o.workerCIDRs, Limits: limits, DebugTimeout: 20 * time.Second, MaxRunDuration: 5 * time.Minute,
		UserAgent: "api-auto-test-e2e", HeartbeatEvery: time.Second,
	}, svc, q, &runner.Local{Binary: k6, Grace: 5 * time.Second}, logger)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := w.Run(ctx); err != nil {
			t.Errorf("worker: %v", err)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })

	return &env{t: t, server: srv, testbed: tb, marker: "e2e" + testutil.RandomSuffix(t)}
}

type resp struct {
	code int
	body []byte
}

func (e *env) do(user, method, path string, body any) resp {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(context.Background(), method, e.server.URL+"/api/v1"+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-Test-User", user)
	res, err := e.server.Client().Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return resp{code: res.StatusCode, body: b}
}

func (e *env) must(code int, user, method, path string, body, out any) {
	e.t.Helper()
	r := e.do(user, method, path, body)
	if r.code != code {
		e.t.Fatalf("%s %s = %d, want %d: %s", method, path, r.code, code, r.body)
	}
	if out != nil {
		if err := json.Unmarshal(r.body, out); err != nil {
			e.t.Fatalf("decode %s: %v", r.body, err)
		}
	}
}

func (e *env) waitRun(ws, id string, timeout time.Duration) domain.Run {
	e.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		var run domain.Run
		e.must(http.StatusOK, "alice", http.MethodGet, ws+"/runs/"+id, nil, &run)
		if run.Status.Terminal() {
			return run
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("run %s still %s after %s", id, run.Status, timeout)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

type fixture struct {
	ws      string
	wsID    uint64
	envID   uint64
	bearer  uint64
	basic   uint64
	colID   uint64
	request func(name, method, path string, auth uint64, checks []map[string]any) uint64
}

func (e *env) fixture() fixture {
	var w domain.Workspace
	e.must(http.StatusCreated, "alice", http.MethodPost, "/workspaces", map[string]any{"name": "E2E"}, &w)
	ws := fmt.Sprintf("/workspaces/%d", w.ID)
	var envr domain.Environment
	e.must(http.StatusCreated, "alice", http.MethodPost, ws+"/environments", map[string]any{"name": "Testbed", "variables": []map[string]any{
		{"key": "baseUrl", "value": e.testbed, "isSecret": false},
		{"key": "echoSecret", "value": "env-secret-9f3k", "isSecret": true},
	}}, &envr)
	var bearer, basic domain.AuthProfile
	e.must(http.StatusCreated, "alice", http.MethodPost, ws+"/auth-profiles", map[string]any{"name": "Bearer", "type": "bearer", "secrets": map[string]any{"token": "testbed-token"}}, &bearer)
	e.must(http.StatusCreated, "alice", http.MethodPost, ws+"/auth-profiles", map[string]any{"name": "Basic", "type": "basic",
		"config": map[string]any{"username": "testuser"}, "secrets": map[string]any{"password": "testpass"}}, &basic)
	var col domain.Collection
	e.must(http.StatusCreated, "alice", http.MethodPost, ws+"/collections", map[string]any{"name": "Testbed"}, &col)
	f := fixture{ws: ws, wsID: w.ID, envID: envr.ID, bearer: bearer.ID, basic: basic.ID, colID: col.ID}
	f.request = func(name, method, path string, auth uint64, checks []map[string]any) uint64 {
		body := map[string]any{
			"collectionId": col.ID, "name": name, "method": method, "url": "{{baseUrl}}" + path,
			"queryParams": []map[string]any{{"key": "marker", "value": e.marker, "enabled": true}},
			"checks":      checks,
		}
		if method != "GET" && method != "DELETE" {
			body["bodyType"], body["body"] = "json", `{"n": {{$randomInt(1,100)}}}`
		}
		if auth != 0 {
			body["authMode"], body["authProfileId"] = "profile", auth
		} else {
			body["authMode"] = "none"
		}
		var r domain.Request
		e.must(http.StatusCreated, "alice", http.MethodPost, ws+"/requests", body, &r)
		return r.ID
	}
	return f
}

func load(vus, seconds int, thresholds ...map[string]any) map[string]any {
	if thresholds == nil {
		thresholds = []map[string]any{}
	}
	return map[string]any{"kind": "load", "spec": map[string]any{
		"executor": "constant-vus", "vus": vus, "durationSec": seconds,
		// Keeps traffic within the testbed's request log and exercises think time.
		"thinkTime": map[string]any{"minMs": 50, "maxMs": 100},
	}, "thresholds": thresholds}
}

// TestLoadRunsAgainstTestbed covers every method with bearer and basic auth,
// metrics/summary persistence, thresholds, the live stream and quotas.
func TestLoadRunsAgainstTestbed(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	e.must(http.StatusOK, "admin", http.MethodPut, fmt.Sprintf("/admin/workspaces/%d/quota", f.wsID),
		map[string]any{"maxVus": 10, "maxDurationSec": 120, "maxConcurrentRuns": 5, "maxRunsPerDay": 100}, nil)

	allChecks := map[string]any{"metric": "checks", "stat": "rate", "op": ">=", "value": 1}
	noErrors := map[string]any{"metric": "http_req_failed", "stat": "rate", "op": "<", "value": 0.01}
	type started struct {
		method, auth, id string
	}
	var runs []started
	for i, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		auth, path, name := f.bearer, "/auth/bearer", "bearer"
		if i%2 == 1 {
			auth, path, name = f.basic, "/auth/basic", "basic"
		}
		reqID := f.request(m+" "+name, m, path, auth, []map[string]any{
			{"type": "status_in", "statuses": []int{200}},
			{"type": "jsonpath_equals", "path": "$.method", "equals": m},
		})
		var run domain.Run
		e.must(http.StatusAccepted, "alice", http.MethodPost, f.ws+"/runs",
			map[string]any{"requestId": reqID, "environmentId": f.envID, "load": load(2, 2, allChecks, noErrors)}, &run)
		// A fast worker may already have claimed it.
		if (run.Status != domain.RunQueued && run.Status != domain.RunRunning) || run.TargetHost != "127.0.0.1" {
			t.Fatalf("started run = %+v", run)
		}
		runs = append(runs, started{m, name, run.ID})
	}

	// Watch the first run live over the WebSocket.
	streamEvents := make(chan []domain.RunEvent, 1)
	go func() { streamEvents <- e.stream(f.ws, runs[0].id) }()

	for _, r := range runs {
		run := e.waitRun(f.ws, r.id, 90*time.Second)
		if run.Status != domain.RunPassed || run.ExitCode == nil || *run.ExitCode != 0 {
			t.Errorf("%s with %s: status %s exit %v error %q", r.method, r.auth, run.Status, run.ExitCode, run.Error)
			continue
		}
		s := run.Summary
		if s == nil || s.TotalRequests == 0 || s.FailedRequests != 0 || s.Duration.P95 <= 0 || s.MaxVUs != 2 {
			t.Errorf("%s summary = %+v", r.method, s)
			continue
		}
		if len(s.Checks) != 2 || s.Checks[0].Fails != 0 || len(s.Thresholds) != 2 || !s.Thresholds[0].OK || s.StatusCodes["200"] != s.TotalRequests {
			t.Errorf("%s checks/thresholds = %+v / %+v / %v", r.method, s.Checks, s.Thresholds, s.StatusCodes)
		}
		var metrics struct{ Items []domain.MetricSample }
		e.must(http.StatusOK, "alice", http.MethodGet, f.ws+"/runs/"+r.id+"/metrics", nil, &metrics)
		var total uint32
		for _, m := range metrics.Items {
			total += m.Requests
		}
		if len(metrics.Items) < 2 || uint64(total) != s.TotalRequests {
			t.Errorf("%s per-second metrics: %d rows, %d requests (summary %d)", r.method, len(metrics.Items), total, s.TotalRequests)
		}
	}

	// The testbed saw authenticated requests with every method.
	seen := e.testbedRequests()
	for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		if seen[m] == 0 {
			t.Errorf("testbed saw no authenticated %s requests: %v", m, seen)
		}
	}

	// The history list carries what the table needs (load name, summary) without a detail call per row.
	var page struct{ Items []domain.Run }
	e.must(http.StatusOK, "alice", http.MethodGet, f.ws+"/runs", nil, &page)
	if len(page.Items) < len(runs) {
		t.Fatalf("list has %d runs, want at least %d", len(page.Items), len(runs))
	}
	for _, item := range page.Items[:len(runs)] {
		if item.Summary == nil || item.Summary.TotalRequests == 0 || item.Load == nil || item.Load.Name == "" {
			t.Errorf("list item %s lacks summary or load name: %+v", item.ID, item)
		}
		if item.Request != nil {
			t.Errorf("list item %s includes the full request snapshot", item.ID)
		}
	}

	select {
	case evs := <-streamEvents:
		var gotMetrics, gotFinal bool
		for _, ev := range evs {
			if ev.Type == "metrics" && len(ev.Samples) > 0 {
				gotMetrics = true
			}
			if ev.Type == "status" && ev.Run != nil && ev.Run.Status == domain.RunPassed && ev.Run.Summary != nil {
				gotFinal = true
			}
		}
		if !gotMetrics || !gotFinal {
			t.Errorf("stream events: metrics=%v final=%v (%d events)", gotMetrics, gotFinal, len(evs))
		}
	case <-time.After(30 * time.Second):
		t.Error("stream did not finish")
	}

	t.Run("threshold failure", func(t *testing.T) {
		reqID := f.request("always 500", "GET", "/status/500", 0, nil)
		var run domain.Run
		e.must(http.StatusAccepted, "alice", http.MethodPost, f.ws+"/runs",
			map[string]any{"requestId": reqID, "environmentId": f.envID, "load": load(1, 2, noErrors)}, &run)
		run = e.waitRun(f.ws, run.ID, 60*time.Second)
		if run.Status != domain.RunFailed || run.ExitCode == nil || *run.ExitCode != 99 {
			t.Fatalf("status %s exit %v error %q", run.Status, run.ExitCode, run.Error)
		}
		if run.Summary == nil || len(run.Summary.Thresholds) != 1 || run.Summary.Thresholds[0].OK || run.Summary.FailedRequests == 0 {
			t.Fatalf("summary = %+v", run.Summary)
		}
	})

	t.Run("quota rejection names the limit", func(t *testing.T) {
		reqID := f.request("quota", "GET", "/echo", 0, nil)
		r := e.do("alice", http.MethodPost, f.ws+"/runs", map[string]any{"requestId": reqID, "environmentId": f.envID, "load": load(50, 5)})
		if r.code != http.StatusForbidden || !strings.Contains(string(r.body), "quota_exceeded") || !strings.Contains(string(r.body), "maxVus") {
			t.Fatalf("quota response = %d %s", r.code, r.body)
		}
		r = e.do("alice", http.MethodPost, f.ws+"/runs", map[string]any{"requestId": reqID, "environmentId": f.envID, "load": load(1, 600)})
		if r.code != http.StatusForbidden || !strings.Contains(string(r.body), "maxDurationSec") {
			t.Fatalf("duration quota response = %d %s", r.code, r.body)
		}
	})
}

func (e *env) stream(ws, id string) []domain.RunEvent {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	u := "ws" + strings.TrimPrefix(e.server.URL, "http") + "/api/v1" + ws + "/runs/" + id + "/stream"
	conn, _, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPHeader: http.Header{"X-Test-User": {"alice"}}}) //nolint:bodyclose // the library owns the handshake response body
	if err != nil {
		e.t.Errorf("dial stream: %v", err)
		return nil
	}
	defer func() { _ = conn.CloseNow() }()
	var evs []domain.RunEvent
	for {
		_, b, err := conn.Read(ctx)
		if err != nil {
			return evs
		}
		var ev domain.RunEvent
		if json.Unmarshal(b, &ev) == nil {
			evs = append(evs, ev)
		}
	}
}

// testbedRequests counts this test's successful authenticated requests per method.
func (e *env) testbedRequests() map[string]int {
	e.t.Helper()
	res, err := http.Get(e.testbed + "/_testbed/requests?path=/auth/") //nolint:noctx // test helper
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var body struct {
		Requests []struct {
			Method, Path, Query, Authorization string
			Status                             int
		}
	}
	_ = json.NewDecoder(res.Body).Decode(&body)
	out := map[string]int{}
	for _, r := range body.Requests {
		if strings.Contains(r.Query, e.marker) && r.Status == 200 &&
			(r.Authorization == "Bearer testbed-token" || r.Authorization == "Basic dGVzdHVzZXI6dGVzdHBhc3M=") {
			out[r.Method]++
		}
	}
	return out
}

func TestAbortRun(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	reqID := f.request("slow", "GET", "/slow?ms=100", 0, nil)
	var run domain.Run
	e.must(http.StatusAccepted, "alice", http.MethodPost, f.ws+"/runs",
		map[string]any{"requestId": reqID, "environmentId": f.envID, "load": load(1, 60)}, &run)

	deadline := time.Now().Add(30 * time.Second)
	for run.Status != domain.RunRunning {
		if time.Now().After(deadline) {
			t.Fatalf("run never started: %+v", run)
		}
		time.Sleep(200 * time.Millisecond)
		e.must(http.StatusOK, "alice", http.MethodGet, f.ws+"/runs/"+run.ID, nil, &run)
	}
	time.Sleep(2 * time.Second) // let it produce some traffic
	start := time.Now()
	e.must(http.StatusAccepted, "alice", http.MethodPost, f.ws+"/runs/"+run.ID+"/abort", nil, nil)
	run = e.waitRun(f.ws, run.ID, 30*time.Second)
	if run.Status != domain.RunAborted || time.Since(start) > 20*time.Second {
		t.Fatalf("status %s after %s (error %q)", run.Status, time.Since(start), run.Error)
	}
	if run.Summary == nil || run.Summary.TotalRequests == 0 {
		t.Errorf("aborted run should keep its partial summary: %+v", run.Summary)
	}
	if r := e.do("alice", http.MethodPost, f.ws+"/runs/"+run.ID+"/abort", nil); r.code != http.StatusConflict {
		t.Errorf("second abort = %d", r.code)
	}

	// Aborting a queued run never starts it.
	var q domain.Run
	e.must(http.StatusAccepted, "alice", http.MethodPost, f.ws+"/runs",
		map[string]any{"requestId": reqID, "environmentId": f.envID, "load": load(1, 30)}, &q)
	e.must(http.StatusAccepted, "alice", http.MethodPost, f.ws+"/runs/"+q.ID+"/abort", nil, &q)
	q = e.waitRun(f.ws, q.ID, 10*time.Second)
	if q.Status != domain.RunAborted || q.StartedAt != nil && q.Summary != nil {
		t.Errorf("queued abort = %+v", q)
	}

	var page struct {
		Items []domain.AuditEntry
	}
	e.must(http.StatusOK, "alice", http.MethodGet, f.ws+"/audit-logs?limit=100", nil, &page)
	actions := map[string]int{}
	for _, a := range page.Items {
		actions[a.Action]++
	}
	if actions["run.start"] != 2 || actions["run.abort"] != 2 {
		t.Errorf("audit actions = %v", actions)
	}
}

func TestDebugSend(t *testing.T) {
	// The worker blocks the metadata range at the k6 level even though the
	// API allows private targets (the testbed runs on loopback).
	e := setup(t, options{allowPrivate: true, workerCIDRs: []string{"169.254.0.0/16"}})
	f := e.fixture()

	reqID := f.request("bearer debug", "POST", "/auth/bearer", f.bearer, nil)
	var res domain.DebugResult
	e.must(http.StatusOK, "alice", http.MethodPost, fmt.Sprintf("%s/requests/%d/send", f.ws, reqID), map[string]any{"environmentId": f.envID}, &res)
	if res.Status != domain.RunPassed || res.Response == nil || res.Response.Status != 200 || len(res.Checks) != 1 || !res.Checks[0].Passed {
		t.Fatalf("debug result = %+v / %+v", res, res.Response)
	}
	if got := res.Request.Headers["Authorization"]; len(got) != 1 || got[0] != "Bearer ***" {
		t.Errorf("Authorization not masked: %v", got)
	}
	if res.Request.Method != "POST" || !strings.Contains(res.Request.URL, e.marker) || !strings.Contains(res.Request.Body, `"n":`) {
		t.Errorf("request = %+v", res.Request)
	}
	if res.Response.Timings["duration"] <= 0 || !strings.Contains(res.Response.Body, `"authenticated":true`) {
		t.Errorf("response = %+v", res.Response)
	}

	// Unsaved edits: an echo of a secret env variable comes back masked.
	override := map[string]any{"name": "echo", "method": "GET", "url": "{{baseUrl}}/echo",
		"headers":  []map[string]any{{"key": "X-Secret", "value": "{{echoSecret}}", "enabled": true}, {"key": "X-Missing", "value": "{{nope}}", "enabled": true}},
		"authMode": "none"}
	raw := e.do("alice", http.MethodPost, fmt.Sprintf("%s/requests/%d/send", f.ws, reqID), map[string]any{"environmentId": f.envID, "request": override})
	if raw.code != http.StatusOK || strings.Contains(string(raw.body), "env-secret-9f3k") || strings.Contains(string(raw.body), "testbed-token") {
		t.Fatalf("debug response leaks a secret or failed: %d %s", raw.code, raw.body)
	}
	_ = json.Unmarshal(raw.body, &res)
	if !strings.Contains(res.Response.Body, `"X-Secret":["***"]`) || len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "nope") {
		t.Errorf("echo = %s / warnings %v", res.Response.Body, res.Warnings)
	}

	// A redirect into the metadata range is stopped inside k6.
	redirect := map[string]any{"name": "redirect", "method": "GET", "url": "{{baseUrl}}/redirect-to?url=http://169.254.169.254/latest/meta-data", "authMode": "none"}
	e.must(http.StatusOK, "alice", http.MethodPost, fmt.Sprintf("%s/requests/%d/send", f.ws, reqID), map[string]any{"environmentId": f.envID, "request": redirect}, &res)
	if res.Response == nil || res.Response.Status != 0 || !strings.Contains(res.Response.Error, "blacklisted") || res.Status != domain.RunFailed {
		t.Fatalf("redirect to metadata not blocked: %+v / %+v", res, res.Response)
	}

	// Debug sends are runs of kind debug and do not appear in the load history.
	var page struct{ Items []domain.Run }
	e.must(http.StatusOK, "alice", http.MethodGet, f.ws+"/runs", nil, &page)
	if len(page.Items) != 0 {
		t.Errorf("load history contains debug sends: %+v", page.Items)
	}
	e.must(http.StatusOK, "alice", http.MethodGet, f.ws+"/runs?kind=debug", nil, &page)
	if len(page.Items) != 3 {
		t.Errorf("debug history = %d runs", len(page.Items))
	}
}

func TestGuardBlocksPrivateTargets(t *testing.T) {
	e := setup(t, options{allowPrivate: false})
	f := e.fixture() // baseUrl points at the loopback testbed: blocked too
	var col domain.Collection
	e.must(http.StatusCreated, "alice", http.MethodPost, f.ws+"/collections", map[string]any{"name": "SSRF"}, &col)
	var meta domain.Request
	e.must(http.StatusCreated, "alice", http.MethodPost, f.ws+"/requests",
		map[string]any{"collectionId": col.ID, "name": "metadata", "url": "http://169.254.169.254/latest/meta-data/", "authMode": "none"}, &meta)
	loopback := f.request("loopback", "GET", "/echo", 0, nil)

	for _, tc := range []struct {
		name  string
		reqID uint64
		host  string
	}{{"cloud metadata", meta.ID, "169.254.169.254"}, {"loopback via environment", loopback, "127.0.0.1"}} {
		t.Run(tc.name, func(t *testing.T) {
			r := e.do("alice", http.MethodPost, f.ws+"/runs", map[string]any{"requestId": tc.reqID, "environmentId": f.envID, "load": load(1, 1)})
			if r.code != http.StatusForbidden || !strings.Contains(string(r.body), "target_blocked") || !strings.Contains(string(r.body), tc.host) {
				t.Fatalf("run start = %d %s", r.code, r.body)
			}
			r = e.do("alice", http.MethodPost, fmt.Sprintf("%s/requests/%d/send", f.ws, tc.reqID), map[string]any{"environmentId": f.envID})
			if r.code != http.StatusForbidden || !strings.Contains(string(r.body), "target_blocked") {
				t.Fatalf("debug send = %d %s", r.code, r.body)
			}
		})
	}
	var page struct{ Items []domain.Run }
	e.must(http.StatusOK, "alice", http.MethodGet, f.ws+"/runs", nil, &page)
	if len(page.Items) != 0 {
		t.Fatalf("blocked runs were created: %+v", page.Items)
	}
}
