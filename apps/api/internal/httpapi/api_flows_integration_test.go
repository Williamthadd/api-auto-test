package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/guard"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
)

// fakeQueue records what was queued; nothing runs.
type fakeQueue struct {
	mu   sync.Mutex
	jobs []string // "<kind> <public id>"
}

func (q *fakeQueue) Enqueue(_ context.Context, kind domain.RunKind, id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.jobs = append(q.jobs, string(kind)+" "+id)
	return nil
}
func (q *fakeQueue) SendControl(context.Context, string, string) error { return nil }
func (q *fakeQueue) WaitDebugResult(context.Context, string, time.Duration) ([]byte, error) {
	return nil, errors.New("no worker in this test")
}
func (q *fakeQueue) Publish(context.Context, string, domain.RunEvent) error { return nil }

func (api *testAPI) enableRuns(allowPrivate bool) *fakeQueue {
	api.t.Helper()
	g, err := guard.New(allowPrivate, nil, nil)
	if err != nil {
		api.t.Fatal(err)
	}
	q := &fakeQueue{}
	api.svc.EnableRuns(q, g, service.RunPolicy{})
	return q
}

type m = map[string]any

func flowBody(name string, nodes, edges []m) m {
	return m{"name": name, "nodes": nodes, "edges": edges}
}

func TestFlowsCRUDIntegration(t *testing.T) {
	t.Parallel()
	api := newTestAPI(t)
	_, ws := api.workspace("alice", "A")
	_, wsM := api.workspace("mallory", "M")
	api.do("bob", http.MethodGet, "/me", nil).expect(http.StatusOK)
	api.do("alice", http.MethodPost, ws+"/members", m{"email": "bob@example.test", "role": "viewer"}).expect(http.StatusCreated)

	col := create[domain.Collection](api, "alice", ws+"/collections", m{"name": "C"})
	newReq := func(name string) domain.Request {
		return create[domain.Request](api, "alice", ws+"/requests", m{"collectionId": col.ID, "name": name, "url": "http://127.0.0.1:1/" + name})
	}
	a, b := newReq("a"), newReq("b")
	mcol := create[domain.Collection](api, "mallory", wsM+"/collections", m{"name": "C"})
	foreign := create[domain.Request](api, "mallory", wsM+"/requests", m{"collectionId": mcol.ID, "name": "x", "url": "http://127.0.0.1:1/x"})

	nodes := []m{{"id": "n1", "requestId": a.ID, "x": 10.5, "y": 20}, {"id": "n2", "requestId": b.ID, "x": 300, "y": 20, "onFailure": "continue", "retries": 2}}
	edges := []m{{"id": "e1", "source": "n1", "target": "n2", "mappings": []m{{"from": "body", "path": "$.id", "to": "query", "name": "id"}}}}
	f := create[domain.Flow](api, "alice", ws+"/flows", flowBody(" Checkout ", nodes, edges))
	if f.Name != "Checkout" || len(f.Nodes) != 2 || f.Nodes[0].X != 10.5 || f.Nodes[0].OnFailure != domain.FlowStop ||
		f.Nodes[1].Retries != 2 || len(f.Edges) != 1 || len(f.Edges[0].Mappings) != 1 || f.LastRun != nil {
		t.Fatalf("flow = %+v", f)
	}
	path := fmt.Sprintf("%s/flows/%d", ws, f.ID)

	// An empty flow is fine: that is how one starts.
	empty := create[domain.Flow](api, "alice", ws+"/flows", m{"name": "Empty"})
	if empty.Nodes == nil || empty.Edges == nil {
		t.Errorf("lists must encode as []: %+v", empty)
	}
	api.do("alice", http.MethodPost, ws+"/flows", m{"name": "Empty"}).expect(http.StatusConflict)

	// Refusals: a request of another workspace, a loop, an unknown field.
	r := api.do("alice", http.MethodPost, ws+"/flows", flowBody("F", []m{{"id": "n1", "requestId": foreign.ID}}, nil)).expect(http.StatusBadRequest)
	if got := r.fieldNames(); !slices.Equal(got, []string{"nodes[0].requestId"}) {
		t.Errorf("foreign request: %v", got)
	}
	loop := append(slices.Clone(edges), m{"id": "e2", "source": "n2", "target": "n1"})
	api.do("alice", http.MethodPut, path, flowBody("Checkout", nodes, loop)).expect(http.StatusBadRequest)
	api.do("alice", http.MethodPut, path, m{"name": "Checkout", "script": "x"}).expect(http.StatusBadRequest)

	// Deleting a request does not lock the flow: other edits can still be saved,
	// but the missing request cannot be used again somewhere else.
	api.do("alice", http.MethodDelete, fmt.Sprintf("%s/requests/%d", ws, b.ID), nil).expect(http.StatusNoContent)
	var upd domain.Flow
	api.do("alice", http.MethodPut, path, flowBody("Checkout 2", nodes, nil)).expect(http.StatusOK).decode(&upd)
	if upd.Name != "Checkout 2" || len(upd.Edges) != 0 || len(upd.Nodes) != 2 {
		t.Errorf("update = %+v", upd)
	}
	api.do("alice", http.MethodPut, fmt.Sprintf("%s/flows/%d", ws, empty.ID), flowBody("Empty", nodes, nil)).expect(http.StatusBadRequest)

	// Viewers read, editors write, other workspaces see nothing.
	if l := get[listResponse[domain.Flow]](api, "bob", ws+"/flows"); len(l.Items) != 2 || l.Items[0].Name != "Checkout 2" {
		t.Errorf("list = %+v", l.Items)
	}
	api.do("bob", http.MethodPost, ws+"/flows", m{"name": "V"}).expect(http.StatusForbidden)
	api.do("bob", http.MethodPut, path, m{"name": "V"}).expect(http.StatusForbidden)
	api.do("bob", http.MethodDelete, path, nil).expect(http.StatusForbidden)
	for _, base := range []string{ws, wsM} {
		p := fmt.Sprintf("%s/flows/%d", base, f.ID)
		api.do("mallory", http.MethodGet, p, nil).expect(http.StatusNotFound)
		api.do("mallory", http.MethodPut, p, m{"name": "pwned"}).expect(http.StatusNotFound)
		api.do("mallory", http.MethodDelete, p, nil).expect(http.StatusNotFound)
	}
	if l := get[listResponse[domain.Flow]](api, "mallory", wsM+"/flows"); len(l.Items) != 0 {
		t.Errorf("mallory sees %+v", l.Items)
	}
	api.do("alice", http.MethodDelete, path, nil).expect(http.StatusNoContent)
	api.do("alice", http.MethodGet, path, nil).expect(http.StatusNotFound)
}

func TestFlowRunsIntegration(t *testing.T) {
	t.Parallel()
	api := newTestAPI(t)
	q := api.enableRuns(true)
	wsID, ws := api.workspace("alice", "A")
	_, wsM := api.workspace("mallory", "M")
	api.do("bob", http.MethodGet, "/me", nil).expect(http.StatusOK)
	api.do("alice", http.MethodPost, ws+"/members", m{"email": "bob@example.test", "role": "viewer"}).expect(http.StatusCreated)
	quota := func(q domain.Quota) {
		api.do("admin-ops", http.MethodPut, fmt.Sprintf("/admin/workspaces/%d/quota", wsID), q).expect(http.StatusOK)
	}
	quota(domain.Quota{MaxVUs: 10, MaxDurationSec: 60, MaxConcurrentRuns: 50, MaxRunsPerDay: 1})

	prof := create[domain.AuthProfile](api, "alice", ws+"/auth-profiles", m{"name": "Token", "type": "bearer", "secrets": m{"token": "s3cret-token"}})
	env := create[domain.Environment](api, "alice", ws+"/environments", m{"name": "Dev", "variables": []m{
		{"key": "baseUrl", "value": "http://127.0.0.1:1"}, {"key": "apiKey", "value": "s3cret-var", "isSecret": true}}})
	col := create[domain.Collection](api, "alice", ws+"/collections", m{"name": "C"})
	newReq := func(name string, extra m) domain.Request {
		body := m{"collectionId": col.ID, "name": name, "url": "{{baseUrl}}/" + name}
		for k, v := range extra {
			body[k] = v
		}
		return create[domain.Request](api, "alice", ws+"/requests", body)
	}
	login := newReq("login", m{"authMode": "profile", "authProfileId": prof.ID})
	save := newReq("save", m{"method": "POST", "bodyType": "json", "body": `{"id":0}`})
	socket := newReq("socket", m{"protocol": "websocket", "url": "ws://127.0.0.1:1/ws",
		"ws": m{"sessionMode": "steps", "steps": []m{{"type": "close"}}}})

	node := func(id string, req domain.Request, x int, extra m) m {
		n := m{"id": id, "requestId": req.ID, "x": x, "y": 0}
		for k, v := range extra {
			n[k] = v
		}
		return n
	}
	line := func(id, s, t string, mappings ...m) m {
		return m{"id": id, "source": s, "target": t, "mappings": mappings}
	}
	toBody := func(name string) m { return m{"from": "body", "path": "$.id", "to": "body", "name": name} }
	flow := create[domain.Flow](api, "alice", ws+"/flows", flowBody("Main", []m{
		node("second", save, 0, m{"retries": 1}), node("first", login, 300, nil), node("off", login, 600, m{"disabled": true}),
	}, []m{line("e", "first", "second", toBody("id")), line("o", "second", "off")}))
	path := fmt.Sprintf("%s/flows/%d", ws, flow.ID)

	api.do("bob", http.MethodPost, path+"/run", m{"environmentId": env.ID}).expect(http.StatusForbidden)
	api.do("mallory", http.MethodPost, path+"/run", nil).expect(http.StatusNotFound)
	api.do("mallory", http.MethodPost, fmt.Sprintf("%s/flows/%d/run", wsM, flow.ID), nil).expect(http.StatusNotFound)

	var run domain.Run
	api.do("alice", http.MethodPost, path+"/run", m{"environmentId": env.ID}).expect(http.StatusAccepted).decode(&run)
	if run.Kind != domain.RunKindFlow || run.Status != domain.RunQueued || run.RequestName != "Main" || run.FlowID == nil ||
		*run.FlowID != flow.ID || run.TargetHost != "127.0.0.1" || run.Steps == nil || *run.Steps != (domain.FlowRunCounts{Total: 2}) {
		t.Fatalf("run = %+v", run)
	}
	if !slices.Equal(q.jobs, []string{"flow " + run.ID}) {
		t.Errorf("queued = %v", q.jobs)
	}
	steps := get[listResponse[domain.RunStep]](api, "bob", ws+"/runs/"+run.ID+"/steps").Items
	if len(steps) != 2 || steps[0].NodeID != "first" || steps[1].NodeID != "second" || steps[1].Method != "POST" || steps[0].Status != domain.StepPending {
		t.Fatalf("steps = %+v", steps)
	}
	api.do("mallory", http.MethodGet, ws+"/runs/"+run.ID+"/steps", nil).expect(http.StatusNotFound)
	api.do("mallory", http.MethodGet, wsM+"/runs/"+run.ID+"/steps/first", nil).expect(http.StatusNotFound)
	api.do("alice", http.MethodGet, ws+"/runs/"+run.ID+"/steps/nope", nil).expect(http.StatusNotFound)

	// The worker gets the secrets; nothing stored contains them.
	job, err := api.svc.ClaimRun(t.Context(), run.ID, "w1")
	if err != nil || job == nil || job.Flow == nil {
		t.Fatalf("claim = %+v, %v", job, err)
	}
	if job.FlowAuthSecrets[prof.ID]["token"] != "s3cret-token" || job.EnvSecrets["apiKey"] != "s3cret-var" || job.Flow.TimeLimitSec != 60 {
		t.Errorf("job = %+v", job)
	}
	second := job.Flow.Steps[1]
	if second.Retries != 1 || len(second.Inputs) != 1 || second.Inputs[0].FromStep != 0 || second.Inputs[0].Name != "id" {
		t.Errorf("second step = %+v", second)
	}
	var stored string
	if err := api.db.QueryRowContext(t.Context(), "SELECT CONCAT(f.snapshot, r.request_snapshot) FROM run_flows f JOIN runs r ON r.id = f.run_id").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "s3cret") {
		t.Error("a snapshot contains a secret value")
	}

	// Step results, and what a run that ends early leaves behind.
	code := 200
	detail := domain.NewStepDetail()
	detail.Response = &domain.DebugResponse{Status: 200, Body: `{"id":7}`}
	if err := api.svc.RecordStep(t.Context(), job.RunID, domain.RunStep{Seq: 0, Status: domain.StepPassed, HTTPStatus: &code, Attempts: 1, DurationMs: 12}, &detail); err != nil {
		t.Fatal(err)
	}
	if err := api.svc.RecordStep(t.Context(), job.RunID, domain.RunStep{Seq: 1, Status: domain.StepRunning, Attempts: 1}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := api.svc.FinishRun(t.Context(), job, service.RunOutcome{Status: domain.RunError, Error: "worker lost"}); err != nil {
		t.Fatal(err)
	}
	got := get[domain.RunStepDetail](api, "bob", ws+"/runs/"+run.ID+"/steps/first")
	if got.Status != domain.StepPassed || got.HTTPStatus == nil || *got.HTTPStatus != 200 || got.Response == nil || got.Response.Body != `{"id":7}` || got.Checks == nil {
		t.Errorf("step = %+v", got)
	}
	if done := get[domain.Run](api, "alice", ws+"/runs/"+run.ID); *done.Steps != (domain.FlowRunCounts{Total: 2, Passed: 1, Failed: 1}) {
		t.Errorf("counts = %+v", done.Steps)
	}

	// History: by flow, and the flow shows its newest run. Load lists stay separate.
	page := get[runsPage](api, "alice", fmt.Sprintf("%s/runs?kind=flow&flowId=%d&page=1", ws, flow.ID))
	if len(page.Items) != 1 || *page.Total != 1 || page.Items[0].Steps == nil || page.Items[0].Steps.Passed != 1 {
		t.Errorf("history = %+v", page)
	}
	if p := get[runsPage](api, "alice", ws+"/runs?kind=flow&flowId=999999"); len(p.Items) != 0 {
		t.Errorf("other flow = %+v", p.Items)
	}
	if p := get[runsPage](api, "alice", ws+"/runs"); len(p.Items) != 0 {
		t.Errorf("load runs = %+v", p.Items)
	}
	if f := get[domain.Flow](api, "alice", path); f.LastRun == nil || f.LastRun.ID != run.ID || f.LastRun.Status != domain.RunError {
		t.Errorf("last run = %+v", f.LastRun)
	}

	// Refusals name the request and the reason.
	refuse := func(name string, nodes, edges []m, code int, want string) {
		t.Helper()
		f := create[domain.Flow](api, "alice", ws+"/flows", flowBody(name, nodes, edges))
		r := api.do("alice", http.MethodPost, fmt.Sprintf("%s/flows/%d/run", ws, f.ID), m{"environmentId": env.ID}).expect(code)
		if !strings.Contains(string(r.Body), want) {
			t.Errorf("%s: %s does not mention %q", name, r.Body, want)
		}
	}
	refuse("empty", nil, nil, 400, "add at least one request")
	refuse("only disabled", []m{node("a", login, 0, m{"disabled": true})}, nil, 400, "add at least one request")
	refuse("websocket", []m{node("a", socket, 0, nil)}, nil, 400, "WebSocket")
	refuse("no body", []m{node("a", save, 0, nil), node("b", login, 1, nil)}, []m{line("e", "a", "b", toBody("id"))}, 400, "has no JSON or form body")
	refuse("bad body field", []m{node("a", login, 0, nil), node("b", save, 1, nil)}, []m{line("e", "a", "b", toBody("user id"))}, 400, "is not a field of a JSON body")
	refuse("disabled source", []m{node("a", login, 0, m{"disabled": true}), node("b", save, 1, nil)}, []m{line("e", "a", "b", toBody("id"))}, 400, "disabled box")
	refuse("long delays", []m{node("a", login, 0, m{"delayMs": 60_001})}, nil, 403, "maxDurationSec")
	gone := newReq("gone", nil)
	goneFlow := create[domain.Flow](api, "alice", ws+"/flows", flowBody("gone", []m{node("a", gone, 0, nil)}, nil))
	api.do("alice", http.MethodDelete, fmt.Sprintf("%s/requests/%d", ws, gone.ID), nil).expect(http.StatusNoContent)
	if r := api.do("alice", http.MethodPost, fmt.Sprintf("%s/flows/%d/run", ws, goneFlow.ID), nil).expect(http.StatusBadRequest); !strings.Contains(string(r.Body), "was deleted") {
		t.Errorf("deleted request: %s", r.Body)
	}
	// Without the environment the target host is unknown.
	if r := api.do("alice", http.MethodPost, path+"/run", nil).expect(http.StatusBadRequest); !strings.Contains(string(r.Body), "login") {
		t.Errorf("unresolved host: %s", r.Body)
	}

	// Flow runs have a daily limit of their own and share the concurrency limit.
	quota(domain.Quota{MaxVUs: 10, MaxDurationSec: 60, MaxConcurrentRuns: 1, MaxRunsPerDay: 1, MaxFlowRunsPerDay: 3})
	api.do("alice", http.MethodPost, path+"/run", m{"environmentId": env.ID}).expect(http.StatusAccepted).decode(&run)
	if r := api.do("alice", http.MethodPost, path+"/run", m{"environmentId": env.ID}).expect(http.StatusForbidden); !strings.Contains(string(r.Body), "maxConcurrentRuns") {
		t.Errorf("concurrency: %s", r.Body)
	}
	api.do("alice", http.MethodPost, ws+"/runs/"+run.ID+"/abort", nil).expect(http.StatusAccepted)
	if s := get[listResponse[domain.RunStep]](api, "alice", ws+"/runs/"+run.ID+"/steps").Items; s[0].Status != domain.StepSkipped {
		t.Errorf("steps of an aborted run = %+v", s)
	}
	quota(domain.Quota{MaxVUs: 10, MaxDurationSec: 60, MaxConcurrentRuns: 5, MaxRunsPerDay: 1, MaxFlowRunsPerDay: 2})
	if r := api.do("alice", http.MethodPost, path+"/run", m{"environmentId": env.ID}).expect(http.StatusForbidden); !strings.Contains(string(r.Body), "maxFlowRunsPerDay") {
		t.Errorf("daily limit: %s", r.Body)
	}

	// The history outlives the flow; deleting a run removes its steps.
	api.do("alice", http.MethodDelete, path, nil).expect(http.StatusNoContent)
	if r := get[domain.Run](api, "alice", ws+"/runs/"+run.ID); r.FlowID != nil || r.RequestName != "Main" {
		t.Errorf("run after deleting its flow = %+v", r)
	}
	for _, r := range get[runsPage](api, "alice", ws+"/runs?kind=flow").Items {
		api.do("alice", http.MethodDelete, ws+"/runs/"+r.ID, nil).expect(http.StatusNoContent)
	}
	var left int
	if err := api.db.QueryRowContext(t.Context(), "SELECT (SELECT COUNT(*) FROM run_steps) + (SELECT COUNT(*) FROM run_flows)").Scan(&left); err != nil || left != 0 {
		t.Errorf("rows left = %d, %v", left, err)
	}
}

// A flow must not be a way around the target guard.
func TestFlowTargetGuardIntegration(t *testing.T) {
	t.Parallel()
	api := newTestAPI(t)
	api.enableRuns(false)
	_, ws := api.workspace("alice", "A")
	col := create[domain.Collection](api, "alice", ws+"/collections", m{"name": "C"})
	req := create[domain.Request](api, "alice", ws+"/requests", m{"collectionId": col.ID, "name": "metadata", "url": "http://169.254.169.254/latest"})
	f := create[domain.Flow](api, "alice", ws+"/flows", flowBody("F", []m{{"id": "a", "requestId": req.ID}}, nil))
	e := api.do("alice", http.MethodPost, fmt.Sprintf("%s/flows/%d/run", ws, f.ID), nil).expect(http.StatusForbidden).errorBody()
	if e.Code != "target_blocked" || !strings.Contains(e.Message, `"metadata"`) {
		t.Errorf("error = %+v", e)
	}
}
