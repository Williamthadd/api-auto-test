package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/k6out"
	"github.com/williamthadd/api-auto-test/apps/api/internal/redact"
	"github.com/williamthadd/api-auto-test/apps/api/internal/runplan"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
)

// flowRecorder follows the console output of a flow run while k6 writes it: it
// stores and publishes every step as soon as it changes, and keeps the log lines.
type flowRecorder struct {
	record  func(step domain.RunStep, detail *domain.StepDetail) // stores and publishes
	red     *redact.Redactor
	maxBody int
	maxLogs int
	steps   []domain.RunStep // current state, in run order
	events  []k6out.DebugEvent
	done    bool // the engine reached the end of the flow
	logs    []k6out.ConsoleLine
	dropped uint32
}

func newFlowRecorder(snap domain.FlowRunSnapshot, red *redact.Redactor, maxBody, maxLogs int, record func(domain.RunStep, *domain.StepDetail)) *flowRecorder {
	f := &flowRecorder{record: record, red: red, maxBody: maxBody, maxLogs: maxLogs}
	for i, st := range snap.Steps {
		f.steps = append(f.steps, domain.RunStep{
			Seq: uint32(i), NodeID: st.NodeID, Name: st.Request.Name, Method: st.Request.Method, Status: domain.StepPending, //nolint:gosec // at most MaxFlowNodes
		})
	}
	return f
}

// stepEvent is the data of the engine's "step" events.
type stepEvent struct {
	Status     domain.StepStatus `json:"status"`
	Attempts   uint32            `json:"attempts"`
	HTTPStatus int               `json:"httpStatus"`
	DurationMs float64           `json:"durationMs"`
	Error      string            `json:"error"`
}

// line handles one line of console output.
func (f *flowRecorder) line(b []byte) {
	log, ev := k6out.ParseConsoleLine(b, runplan.DebugPrefix)
	if log != nil {
		if len(f.logs) < f.maxLogs {
			f.logs = append(f.logs, *log)
		} else {
			f.dropped++
		}
	}
	if ev == nil {
		return
	}
	switch ev.Type {
	case "done":
		f.done = true
	case "step":
		f.step(ev)
	default: // what the current step sent, received and checked
		f.events = append(f.events, *ev)
	}
}

func (f *flowRecorder) step(ev *k6out.DebugEvent) {
	var data stepEvent
	if ev.Iteration < 0 || ev.Iteration >= len(f.steps) || json.Unmarshal(ev.Data, &data) != nil {
		return
	}
	step := &f.steps[ev.Iteration]
	step.Status, step.Attempts = data.Status, data.Attempts
	if data.Status == domain.StepRunning {
		f.record(*step, nil)
		return
	}
	if data.HTTPStatus > 0 {
		step.HTTPStatus = &data.HTTPStatus
	}
	step.DurationMs = uint32(math.Round(min(max(data.DurationMs, 0), math.MaxUint32)))
	step.Error = f.red.String(data.Error)
	detail := f.detail(ev.Iteration)
	f.events = nil
	f.record(*step, &detail)
}

// detail assembles what step i reported, masked and size-limited.
func (f *flowRecorder) detail(i int) domain.StepDetail {
	out := domain.NewStepDetail()
	res := buildDebugResult(f.events, nil, f.red, f.maxBody, f.maxBody)
	for _, it := range res.Iterations {
		if it.Iteration == i {
			out.Request, out.Response, out.Checks, out.Auth, out.Warnings = it.Request, it.Response, it.Checks, it.Auth, it.Warnings
		}
	}
	for _, ev := range f.events {
		var inputs []domain.StepInput
		if ev.Type != "inputs" || ev.Iteration != i || json.Unmarshal(ev.Data, &inputs) != nil {
			continue
		}
		for j := range inputs {
			inputs[j].Value = f.red.String(inputs[j].Value)
		}
		if inputs != nil {
			out.Inputs = inputs
		}
	}
	return out
}

// outcome decides how a flow run whose k6 process ended normally went.
func (f *flowRecorder) outcome(limit time.Duration) (domain.RunStatus, string) {
	if !f.done {
		return domain.RunError, fmt.Sprintf("the flow did not finish within its time limit of %s", limit)
	}
	for _, st := range f.steps {
		if st.Status == domain.StepFailed {
			return domain.RunFailed, fmt.Sprintf("%q: %s", st.Name, st.Error)
		}
	}
	return domain.RunPassed, ""
}

// recordStep stores a step and publishes its new state. The database is the
// record; a lost event only delays the UI.
func (w *Worker) recordStep(ctx context.Context, job *service.RunJob, step domain.RunStep, detail *domain.StepDetail) {
	if err := w.svc.RecordStep(ctx, job.RunID, step, detail); err != nil {
		w.logger.Warn("could not store flow step", "run_id", job.PublicID, "step", step.Seq, "error", err)
	}
	_ = w.q.Publish(ctx, job.PublicID, domain.RunEvent{Type: "steps", Steps: []domain.RunStep{step}})
}
