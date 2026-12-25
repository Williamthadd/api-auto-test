package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
)

// maxFlowSnapshotBytes bounds what one flow run stores and hands to k6: a flow
// of many requests with large bodies or scripts is refused, not cut.
const maxFlowSnapshotBytes = 16 << 20

func toFlow(f repository.Flow) (domain.Flow, error) {
	out := domain.Flow{ID: f.ID, FlowSpec: domain.FlowSpec{Name: f.Name},
		Timestamps: domain.Timestamps{CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt}}
	if err := json.Unmarshal(f.Definition, &out.FlowGraph); err != nil {
		return domain.Flow{}, fmt.Errorf("decode flow %d: %w", f.ID, err)
	}
	out.Normalize()
	return out, nil
}

// latestFlowRuns returns the newest run of each flow in the workspace, by flow id.
func (s *Service) latestFlowRuns(ctx context.Context, a domain.Actor) (map[uint64]*domain.FlowLastRun, error) {
	rows, err := s.store.ListLatestFlowRuns(ctx, a.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list latest flow runs: %w", err)
	}
	out := make(map[uint64]*domain.FlowLastRun, len(rows))
	for _, r := range rows {
		id := repository.IDPtr(r.FlowID)
		if id == nil {
			continue
		}
		last := &domain.FlowLastRun{ID: r.PublicID, Status: domain.RunStatus(r.Status), QueuedAt: r.QueuedAt}
		if r.StartedAt.Valid {
			last.StartedAt = &r.StartedAt.Time
		}
		if r.FinishedAt.Valid {
			last.FinishedAt = &r.FinishedAt.Time
		}
		out[*id] = last
	}
	return out, nil
}

// ListFlows returns the workspace's flows with their newest run.
func (s *Service) ListFlows(ctx context.Context, a domain.Actor) ([]domain.Flow, error) {
	rows, err := s.store.ListFlows(ctx, a.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list flows: %w", err)
	}
	last, err := s.latestFlowRuns(ctx, a)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Flow, 0, len(rows))
	for _, r := range rows {
		f, err := toFlow(r)
		if err != nil {
			return nil, err
		}
		f.LastRun = last[f.ID]
		out = append(out, f)
	}
	return out, nil
}

// GetFlow returns one flow.
func (s *Service) GetFlow(ctx context.Context, a domain.Actor, id uint64) (domain.Flow, error) {
	row, err := s.store.GetFlow(ctx, repository.GetFlowParams{ID: id, WorkspaceID: a.WorkspaceID})
	if err != nil {
		return domain.Flow{}, lookup(err, "flow")
	}
	f, err := toFlow(row)
	if err != nil {
		return domain.Flow{}, err
	}
	last, err := s.latestFlowRuns(ctx, a)
	if err != nil {
		return domain.Flow{}, err
	}
	f.LastRun = last[f.ID]
	return f, nil
}

// checkFlowRequests makes sure every box points at a request of the workspace.
// Boxes in known were already part of the stored flow: their request may have
// been deleted since, which must not stop the user from saving other changes.
func (s *Service) checkFlowRequests(ctx context.Context, a domain.Actor, nodes, known []domain.FlowNode) error {
	ok := map[uint64]bool{}
	for _, n := range known {
		ok[n.RequestID] = true
	}
	var ids []uint64
	for _, n := range nodes {
		if !ok[n.RequestID] && !slices.Contains(ids, n.RequestID) {
			ids = append(ids, n.RequestID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	found, err := s.store.ListRequestIDsIn(ctx, repository.ListRequestIDsInParams{WorkspaceID: a.WorkspaceID, Ids: ids})
	if err != nil {
		return fmt.Errorf("check flow requests: %w", err)
	}
	for _, id := range found {
		ok[id] = true
	}
	var v domain.Validator
	for i, n := range nodes {
		v.Check(ok[n.RequestID], fmt.Sprintf("nodes[%d].requestId", i), "request not found in this workspace")
	}
	return v.Err()
}

func encodeFlow(f *domain.FlowSpec) (json.RawMessage, error) {
	f.Normalize()
	if err := f.Validate(); err != nil {
		return nil, err
	}
	def, err := json.Marshal(f.FlowGraph)
	if err != nil {
		return nil, fmt.Errorf("encode flow: %w", err)
	}
	return def, nil
}

// CreateFlow creates a flow (editor).
func (s *Service) CreateFlow(ctx context.Context, a domain.Actor, f domain.FlowSpec) (domain.Flow, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Flow{}, err
	}
	def, err := encodeFlow(&f)
	if err != nil {
		return domain.Flow{}, err
	}
	if err := s.checkFlowRequests(ctx, a, f.Nodes, nil); err != nil {
		return domain.Flow{}, err
	}
	res, err := s.store.CreateFlow(ctx, repository.CreateFlowParams{WorkspaceID: a.WorkspaceID, Name: f.Name, Definition: def})
	if err != nil {
		return domain.Flow{}, uniqueName(err, "flow", f.Name)
	}
	id, err := repository.LastInsertID(res)
	if err != nil {
		return domain.Flow{}, err
	}
	return s.GetFlow(ctx, a, id)
}

// UpdateFlow replaces a flow (editor). Runs keep the version they started with.
func (s *Service) UpdateFlow(ctx context.Context, a domain.Actor, id uint64, f domain.FlowSpec) (domain.Flow, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Flow{}, err
	}
	before, err := s.GetFlow(ctx, a, id)
	if err != nil {
		return domain.Flow{}, err
	}
	def, err := encodeFlow(&f)
	if err != nil {
		return domain.Flow{}, err
	}
	if err := s.checkFlowRequests(ctx, a, f.Nodes, before.Nodes); err != nil {
		return domain.Flow{}, err
	}
	n, err := s.store.UpdateFlow(ctx, repository.UpdateFlowParams{Name: f.Name, Definition: def, ID: id, WorkspaceID: a.WorkspaceID})
	if err != nil {
		return domain.Flow{}, uniqueName(err, "flow", f.Name)
	}
	if err := affected(n, nil, "flow"); err != nil {
		return domain.Flow{}, err
	}
	return s.GetFlow(ctx, a, id)
}

// DeleteFlow deletes a flow (editor). Its past runs stay in the history.
func (s *Service) DeleteFlow(ctx context.Context, a domain.Actor, id uint64) error {
	if err := a.Require(domain.RoleEditor); err != nil {
		return err
	}
	n, err := s.store.DeleteFlow(ctx, repository.DeleteFlowParams{ID: id, WorkspaceID: a.WorkspaceID})
	return affected(n, err, "flow")
}

// flowStepError says which request of a flow an error is about.
func flowStepError(node int, name string, err error) error {
	var pe *domain.PolicyError
	if errors.As(err, &pe) {
		return &domain.PolicyError{Code: pe.Code, Message: fmt.Sprintf("%q: %s", name, pe.Message)}
	}
	var ve *domain.ValidationError
	if errors.As(err, &ve) {
		var v domain.Validator
		for _, f := range ve.Fields {
			v.Addf(fmt.Sprintf("nodes[%d]", node), "%q: %s: %s", name, f.Field, f.Message)
		}
		return v.Err()
	}
	return err
}

// checkBodyTarget refuses a body mapping that the target request cannot take.
func checkBodyTarget(v *domain.Validator, field, name string, req domain.RequestSpec, m domain.FlowMapping) {
	switch {
	case req.Protocol == domain.ProtocolGraphQL, req.BodyType == domain.BodyJSON:
		v.Check(domain.ValidJSONPath(m.BodyPath()), field,
			fmt.Sprintf("%q is not a field of a JSON body; use a name such as userId or a JSONPath such as $.items[0].id", m.Name))
	case req.BodyType == domain.BodyFormURLEncoded, req.BodyType == domain.BodyMultipart:
	default:
		v.Addf(field, "%q has no JSON or form body, so the body field %q cannot be set", name, m.Name)
	}
}

// buildFlowSnapshot loads and checks every request of a flow and puts the
// steps in execution order. base carries what all steps share.
func (s *Service) buildFlowSnapshot(ctx context.Context, a domain.Actor, f domain.Flow, envID *uint64) (base domain.RunRequestSnapshot, snap domain.FlowRunSnapshot, err error) {
	fail := func(err error) (domain.RunRequestSnapshot, domain.FlowRunSnapshot, error) {
		return domain.RunRequestSnapshot{}, domain.FlowRunSnapshot{}, err
	}
	order, err := f.Order()
	if err != nil {
		return fail(err)
	}
	nodeIndex := map[string]int{} // node id → index in f.Nodes
	for i, n := range f.Nodes {
		nodeIndex[n.ID] = i
	}
	built := map[uint64]domain.RunRequestSnapshot{} // a request may be used by several boxes
	seq := map[string]int{}                         // node id → position in the run
	for _, i := range order {
		n := f.Nodes[i]
		if n.Disabled {
			continue
		}
		req, ok := built[n.RequestID]
		if !ok {
			row, err := s.store.GetRequest(ctx, repository.GetRequestParams{ID: n.RequestID, WorkspaceID: a.WorkspaceID})
			if err != nil {
				if repository.IsNotFound(err) {
					return fail(domain.Invalid(fmt.Sprintf("nodes[%d]", i), "the request of box %d was deleted; remove the box or choose another request", len(seq)+1))
				}
				return fail(fmt.Errorf("load request: %w", err))
			}
			if row.Protocol == repository.RequestsProtocolWebsocket {
				return fail(domain.Invalid(fmt.Sprintf("nodes[%d]", i), "%q is a WebSocket request; flows can run REST and GraphQL requests", row.Name))
			}
			if req, err = s.buildRequestSnapshot(ctx, a, n.RequestID, nil, envID, domain.DatasetUse{}); err != nil {
				return fail(flowStepError(i, row.Name, err))
			}
			built[n.RequestID] = req
		}
		if len(snap.Steps) == 0 {
			base = domain.RunRequestSnapshot{Environment: req.Environment, AllowedHosts: req.AllowedHosts, TargetHost: req.TargetHost}
		}
		seq[n.ID] = len(snap.Steps)
		snap.Steps = append(snap.Steps, domain.FlowRunStep{
			NodeID: n.ID, RequestID: n.RequestID, Request: req.Request, Auth: req.Auth, TargetHost: req.TargetHost,
			OnFailure: n.OnFailure, DelayMs: n.DelayMs, Retries: n.Retries, RetryDelayMs: n.RetryDelayMs, Inputs: []domain.FlowRunInput{},
		})
	}
	if len(snap.Steps) == 0 {
		return fail(domain.Invalid("nodes", "add at least one request before running the flow"))
	}
	var v domain.Validator
	for i, e := range f.Edges {
		target, ok := seq[e.Target]
		if !ok || len(e.Mappings) == 0 {
			continue // the target does not run, or the line only sets the order
		}
		step := &snap.Steps[target]
		source, ok := seq[e.Source]
		if !ok {
			v.Addf(fmt.Sprintf("edges[%d]", i), "%q needs a value from a disabled box; enable that box or remove the value from the line", step.Request.Name)
			continue
		}
		for j, m := range e.Mappings {
			if m.To == domain.FlowToBody {
				checkBodyTarget(&v, fmt.Sprintf("edges[%d].mappings[%d]", i, j), step.Request.Name, step.Request, m)
			}
			step.Inputs = append(step.Inputs, domain.FlowRunInput{FromStep: source, FlowMapping: m})
		}
	}
	if err := v.Err(); err != nil {
		return fail(err)
	}
	// A run's request snapshot describes its request; a flow run has only the
	// flow's name there. The steps' requests are in run_flows.
	base.Request = domain.RequestSpec{
		Name: f.Name, Protocol: domain.ProtocolREST, Method: "GET", QueryParams: []domain.KV{}, Headers: []domain.KV{},
		Cookies: []domain.KV{}, Checks: []domain.Check{}, BodyType: domain.BodyNone,
		Settings: domain.DefaultRequestSettings(), AuthMode: domain.AuthModeNone,
	}
	return base, snap, nil
}

// checkFlowQuota enforces the workspace limits that apply to flows and sets the
// run's time limit. It runs inside the run-creation transaction.
func checkFlowQuota(ctx context.Context, q *repository.Queries, wsID uint64, snap *domain.FlowRunSnapshot, now time.Time) error {
	quota, err := q.GetQuotaForUpdate(ctx, wsID)
	if err != nil {
		return lookup(err, "workspace quota")
	}
	delays := 0
	for _, st := range snap.Steps {
		delays += st.DelayMs
	}
	if sec := (delays + 999) / 1000; sec > int(quota.MaxDurationSec) {
		return domain.QuotaExceeded("maxDurationSec", int64(quota.MaxDurationSec), int64(sec))
	}
	snap.TimeLimitSec = int(quota.MaxDurationSec)
	return checkRunCounts(ctx, q, wsID, quota, domain.RunKindFlow, now)
}

// StartFlow validates and queues a run of a flow (editor).
func (s *Service) StartFlow(ctx context.Context, a domain.Actor, flowID uint64, in domain.StartFlowInput) (domain.Run, error) {
	if err := s.runsReady(); err != nil {
		return domain.Run{}, err
	}
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Run{}, err
	}
	flow, err := s.GetFlow(ctx, a, flowID)
	if err != nil {
		return domain.Run{}, err
	}
	base, snap, err := s.buildFlowSnapshot(ctx, a, flow, in.EnvironmentID)
	if err != nil {
		return domain.Run{}, err
	}
	id := newPublicID()
	hosts := []string{}
	for _, st := range snap.Steps {
		if !slices.Contains(hosts, st.TargetHost) {
			hosts = append(hosts, st.TargetHost)
		}
	}
	err = s.store.Tx(ctx, func(q *repository.Queries) error {
		if err := checkFlowQuota(ctx, q, a.WorkspaceID, &snap, time.Now()); err != nil {
			return err
		}
		snapJSON, err := json.Marshal(snap)
		if err != nil {
			return fmt.Errorf("encode flow snapshot: %w", err)
		}
		if len(snapJSON) > maxFlowSnapshotBytes {
			return domain.Invalid("nodes", "the requests of this flow are too large to run together (%d MB, at most %d MB)",
				(len(snapJSON)+(1<<20)-1)>>20, maxFlowSnapshotBytes>>20)
		}
		if err := s.insertRun(ctx, q, a, domain.RunKindFlow, id, &flowID, base, domain.RunLoadSnapshot{Thresholds: []domain.Threshold{}}, in.EnvironmentID); err != nil {
			return err
		}
		if err := q.CreateRunFlow(ctx, repository.CreateRunFlowParams{Snapshot: snapJSON, PublicID: id}); err != nil {
			return fmt.Errorf("store flow snapshot: %w", err)
		}
		for i, st := range snap.Steps {
			if err := q.CreateRunStep(ctx, repository.CreateRunStepParams{
				Seq: uint32(i), NodeID: st.NodeID, Name: st.Request.Name, Method: st.Request.Method, PublicID: id, //nolint:gosec // at most MaxFlowNodes
			}); err != nil {
				return fmt.Errorf("store flow step: %w", err)
			}
		}
		return s.audit(ctx, q, a, AuditRunStart, "run", 0, map[string]any{
			"runId": id, "flowId": flowID, "steps": len(snap.Steps), "targetHosts": hosts,
		})
	})
	if err != nil {
		return domain.Run{}, err
	}
	if err := s.runs.queue.Enqueue(ctx, domain.RunKindFlow, id); err != nil {
		// Not fatal: the reaper re-enqueues runs that stay queued.
		s.logger.WarnContext(ctx, "enqueue failed; the reaper will retry", "run_id", id, "error", err)
	}
	return s.GetRun(ctx, a, id)
}

func httpStatusPtr(valid bool, code int16) *int {
	if !valid || code <= 0 {
		return nil
	}
	n := int(code)
	return &n
}

// RunSteps returns the steps of a flow run in order, without their requests
// and responses. Other runs have none.
func (s *Service) RunSteps(ctx context.Context, a domain.Actor, publicID string) ([]domain.RunStep, error) {
	run, err := s.runRow(ctx, a, publicID)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.ListRunSteps(ctx, run.ID)
	if err != nil {
		return nil, fmt.Errorf("list run steps: %w", err)
	}
	out := make([]domain.RunStep, len(rows))
	for i, r := range rows {
		out[i] = domain.RunStep{
			Seq: r.Seq, NodeID: r.NodeID, Name: r.Name, Method: r.Method,
			Status:     domain.SettledStep(domain.StepStatus(r.Status), domain.RunStatus(run.Status)),
			HTTPStatus: httpStatusPtr(r.HttpStatus.Valid, r.HttpStatus.Int16), Attempts: r.Attempts, DurationMs: r.DurationMs,
			Error: r.ErrorMessage.String,
		}
	}
	return out, nil
}

// RunStep returns one step of a flow run with its request and response.
func (s *Service) RunStep(ctx context.Context, a domain.Actor, publicID, nodeID string) (domain.RunStepDetail, error) {
	run, err := s.runRow(ctx, a, publicID)
	if err != nil {
		return domain.RunStepDetail{}, err
	}
	r, err := s.store.GetRunStep(ctx, repository.GetRunStepParams{RunID: run.ID, NodeID: nodeID})
	if err != nil {
		return domain.RunStepDetail{}, lookup(err, "step")
	}
	out := domain.RunStepDetail{RunStep: domain.RunStep{
		Seq: r.Seq, NodeID: r.NodeID, Name: r.Name, Method: r.Method,
		Status:     domain.SettledStep(domain.StepStatus(r.Status), domain.RunStatus(run.Status)),
		HTTPStatus: httpStatusPtr(r.HttpStatus.Valid, r.HttpStatus.Int16), Attempts: r.Attempts, DurationMs: r.DurationMs,
		Error: r.ErrorMessage.String,
	}, StepDetail: domain.NewStepDetail()}
	if r.Detail.Valid() {
		if err := json.Unmarshal(r.Detail, &out.StepDetail); err != nil {
			return domain.RunStepDetail{}, fmt.Errorf("decode step %d of %s: %w", r.Seq, publicID, err)
		}
	}
	return out, nil
}

// attachStepCounts fills Steps on the flow runs among runs (ids are their internal ids).
func (s *Service) attachStepCounts(ctx context.Context, runs []domain.Run, ids []uint64) error {
	byID := map[uint64]*domain.Run{}
	var flowIDs []uint64
	for i := range runs {
		if runs[i].Kind == domain.RunKindFlow {
			runs[i].Steps = &domain.FlowRunCounts{}
			byID[ids[i]] = &runs[i]
			flowIDs = append(flowIDs, ids[i])
		}
	}
	if len(flowIDs) == 0 {
		return nil
	}
	rows, err := s.store.CountRunSteps(ctx, flowIDs)
	if err != nil {
		return fmt.Errorf("count run steps: %w", err)
	}
	for _, r := range rows {
		run := byID[r.RunID]
		n := int(r.Steps)
		run.Steps.Total += n
		switch domain.SettledStep(domain.StepStatus(r.Status), run.Status) {
		case domain.StepPassed:
			run.Steps.Passed += n
		case domain.StepFailed:
			run.Steps.Failed += n
		case domain.StepSkipped:
			run.Steps.Skipped += n
		}
	}
	return nil
}
