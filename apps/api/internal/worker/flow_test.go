package worker

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/redact"
	"github.com/williamthadd/api-auto-test/apps/api/internal/runplan"
)

type recorded struct {
	step   domain.RunStep
	detail *domain.StepDetail
}

func recorder(maxBody, maxLogs int, names ...string) (*flowRecorder, *[]recorded) {
	var snap domain.FlowRunSnapshot
	for _, n := range names {
		snap.Steps = append(snap.Steps, domain.FlowRunStep{NodeID: "node-" + n, Request: domain.RequestSpec{Name: n, Method: "GET"}})
	}
	got := &[]recorded{}
	return newFlowRecorder(snap, redact.New([]string{"s3cr3t-value"}), maxBody, maxLogs, func(s domain.RunStep, d *domain.StepDetail) {
		*got = append(*got, recorded{s, d})
	}), got
}

func consoleLine(msg string) []byte {
	b, _ := json.Marshal(map[string]string{"level": "info", "msg": msg})
	return b
}

func engineEvent(kind string, step int, data any) []byte {
	b, _ := json.Marshal(map[string]any{"type": kind, "iteration": step, "data": data})
	return consoleLine(runplan.DebugPrefix + string(b))
}

func TestFlowRecorderStoresStepsAsTheyHappen(t *testing.T) {
	f, got := recorder(10, 2, "login", "save", "never")
	for _, l := range [][]byte{
		engineEvent("step", 0, map[string]any{"status": "running", "attempts": 1}),
		engineEvent("request", 0, map[string]any{"method": "GET", "url": "http://h/?k=s3cr3t-value", "headers": map[string][]string{}, "body": ""}),
		engineEvent("response", 0, map[string]any{"status": 200, "headers": map[string][]string{}, "body": "0123456789abcdef"}),
		engineEvent("checks", 0, []map[string]any{{"name": "ok", "passed": true}}),
		consoleLine("hello s3cr3t-value"),
		engineEvent("step", 0, map[string]any{"status": "passed", "attempts": 1, "httpStatus": 200, "durationMs": 12.6}),
		engineEvent("step", 1, map[string]any{"status": "running", "attempts": 1}),
		engineEvent("inputs", 1, []map[string]any{{"fromStep": 0, "from": "body", "path": "$.t", "to": "query", "name": "t", "value": "s3cr3t-value"}}),
		consoleLine("two"), consoleLine("three"),
		engineEvent("step", 1, map[string]any{"status": "failed", "attempts": 3, "httpStatus": nil, "error": "no s3cr3t-value"}),
		engineEvent("step", 99, map[string]any{"status": "passed"}), // not a step of this flow
		[]byte("not json"),
		engineEvent("done", 1, map[string]any{}),
	} {
		f.line(l)
	}
	if len(*got) != 4 {
		t.Fatalf("recorded %d changes: %+v", len(*got), *got)
	}
	first, second := (*got)[1], (*got)[3]
	if (*got)[0].step.Status != domain.StepRunning || (*got)[0].detail != nil {
		t.Errorf("running = %+v", (*got)[0])
	}
	if first.step.Status != domain.StepPassed || first.step.NodeID != "node-login" || *first.step.HTTPStatus != 200 || first.step.DurationMs != 13 {
		t.Errorf("first = %+v", first.step)
	}
	if d := first.detail; d.Request.URL != "http://h/?k=***" || d.Response.Body != "0123456789" || !d.Response.BodyTruncated || len(d.Checks) != 1 || d.Inputs == nil {
		t.Errorf("first detail = %+v", d)
	}
	if s := second.step; s.Status != domain.StepFailed || s.Attempts != 3 || s.Error != "no ***" || s.HTTPStatus != nil {
		t.Errorf("second = %+v", s)
	}
	// Nothing of the first step leaks into the second one's detail.
	if d := second.detail; d.Request != nil || d.Response != nil || len(d.Checks) != 0 || len(d.Inputs) != 1 || d.Inputs[0].Value != "***" {
		t.Errorf("second detail = %+v", d)
	}
	if len(f.logs) != 2 || f.dropped != 2 {
		t.Errorf("logs = %d, dropped = %d", len(f.logs), f.dropped)
	}
	if st, msg := f.outcome(time.Minute); st != domain.RunFailed || msg != `"save": no ***` {
		t.Errorf("outcome = %s %q", st, msg)
	}
}

// A request that got no response was still sent: that must not get lost.
func TestFlowRecorderKeepsNoResponseApartFromNotSent(t *testing.T) {
	f, got := recorder(10, 2, "timeout", "missing value")
	f.line(engineEvent("step", 0, map[string]any{"status": "failed", "attempts": 1, "httpStatus": 0, "error": "the request failed: request timeout"}))
	f.line(engineEvent("step", 1, map[string]any{"status": "failed", "attempts": 1, "httpStatus": nil, "error": "$.id is not in the response"}))
	if s := (*got)[0].step.HTTPStatus; s == nil || *s != 0 {
		t.Errorf("no response: httpStatus = %v, want 0", s)
	}
	if s := (*got)[1].step.HTTPStatus; s != nil {
		t.Errorf("not sent: httpStatus = %d, want null", *s)
	}
}

func TestFlowRecorderOutcome(t *testing.T) {
	f, _ := recorder(10, 2, "a")
	if st, msg := f.outcome(90 * time.Second); st != domain.RunError || !strings.Contains(msg, "time limit of 1m30s") {
		t.Errorf("cut short = %s %q", st, msg)
	}
	f.line(engineEvent("step", 0, map[string]any{"status": "passed", "attempts": 1}))
	f.line(engineEvent("done", 0, nil))
	if st, msg := f.outcome(time.Minute); st != domain.RunPassed || msg != "" {
		t.Errorf("passed = %s %q", st, msg)
	}
}
