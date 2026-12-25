package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/guard"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
	"github.com/williamthadd/api-auto-test/apps/api/internal/runplan"
	"github.com/williamthadd/api-auto-test/apps/api/internal/scriptcheck"
)

// RunQueue is what run management needs from the job queue.
type RunQueue interface {
	Enqueue(ctx context.Context, kind domain.RunKind, publicID string) error
	SendControl(ctx context.Context, publicID, cmd string) error
	WaitDebugResult(ctx context.Context, publicID string, wait time.Duration) ([]byte, error)
	Publish(ctx context.Context, publicID string, ev domain.RunEvent) error
}

// RunPolicy holds the run-creation safety settings.
type RunPolicy struct {
	RequireAllowlist bool
	RunsDisabled     bool
	DebugTimeout     time.Duration
}

type runDeps struct {
	queue  RunQueue
	guard  *guard.Guard
	policy RunPolicy
}

// EnableRuns wires the queue and target guard needed to start runs.
func (s *Service) EnableRuns(q RunQueue, g *guard.Guard, p RunPolicy) {
	if p.DebugTimeout <= 0 {
		p.DebugTimeout = 30 * time.Second
	}
	s.runs = &runDeps{queue: q, guard: g, policy: p}
}

// Audit actions for runs.
const (
	AuditRunStart  = "run.start"
	AuditRunAbort  = "run.abort"
	AuditRunDelete = "run.delete"
)

func (s *Service) runsReady() error {
	if s.runs == nil {
		return errors.New("run execution is not configured")
	}
	if s.runs.policy.RunsDisabled {
		return &domain.UnavailableError{Code: "runs_disabled", Message: "test runs are currently disabled by the operator"}
	}
	return nil
}

// effectiveAuth resolves a request's auth: none, its own profile, or the
// nearest ancestor collection with a profile.
func effectiveAuthProfile(ctx context.Context, q *repository.Queries, wsID uint64, spec domain.RequestSpec, collectionID uint64) (*uint64, error) {
	switch spec.AuthMode {
	case domain.AuthModeNone:
		return nil, nil
	case domain.AuthModeProfile:
		return spec.AuthProfileID, nil
	}
	id := collectionID
	for range domain.MaxCollectionDepth + 1 {
		c, err := q.GetCollection(ctx, repository.GetCollectionParams{ID: id, WorkspaceID: wsID})
		if err != nil {
			return nil, lookup(err, "collection")
		}
		if p := repository.IDPtr(c.AuthProfileID); p != nil {
			return p, nil
		}
		parent := repository.IDPtr(c.ParentID)
		if parent == nil {
			return nil, nil
		}
		id = *parent
	}
	return nil, nil
}

// buildRequestSnapshot loads and checks everything a run of requestID needs.
// override replaces the saved definition (debug sends of unsaved edits).
func (s *Service) buildRequestSnapshot(ctx context.Context, a domain.Actor, requestID uint64, override *domain.RequestSpec, envID *uint64, use domain.DatasetUse) (domain.RunRequestSnapshot, error) {
	q := s.store.Queries
	row, err := q.GetRequest(ctx, repository.GetRequestParams{ID: requestID, WorkspaceID: a.WorkspaceID})
	if err != nil {
		if repository.IsNotFound(err) {
			return domain.RunRequestSnapshot{}, domain.Invalid("requestId", "request not found in this workspace")
		}
		return domain.RunRequestSnapshot{}, fmt.Errorf("load request: %w", err)
	}
	saved, err := decodeRequest(row)
	if err != nil {
		return domain.RunRequestSnapshot{}, err
	}
	spec := saved.RequestSpec
	if override != nil {
		spec = *override
		spec.Normalize()
		if err := spec.Validate(s.limits); err != nil {
			var v domain.Validator
			v.Merge("request", err)
			return domain.RunRequestSnapshot{}, v.Err()
		}
	}
	spec.FileScript = nil // only the browser runs it
	// The script a run executes is the request's own or the nearest folder's. It is
	// stored in the snapshot (so history stays reproducible) and checked before
	// anything is queued: syntax errors come back with line numbers, and imports
	// outside k6's built-in modules are refused.
	script, err := effectiveHooksScript(ctx, q, a.WorkspaceID, spec, row.CollectionID)
	if err != nil {
		return domain.RunRequestSnapshot{}, err
	}
	spec.HooksScript = script
	if script != nil {
		if issues := scriptcheck.Check(*script); len(issues) > 0 {
			return domain.RunRequestSnapshot{}, scriptError(issues)
		}
	}
	snap := domain.RunRequestSnapshot{RequestID: &requestID, Request: spec}

	snap.Dataset, err = s.datasetSnapshot(ctx, a, use)
	if err != nil {
		return domain.RunRequestSnapshot{}, err
	}

	envSnap, vars, err := s.environmentSnapshot(ctx, a, envID)
	if err != nil {
		return domain.RunRequestSnapshot{}, err
	}
	snap.Environment = envSnap

	profileID, err := effectiveAuthProfile(ctx, q, a.WorkspaceID, spec, row.CollectionID)
	if err != nil {
		return domain.RunRequestSnapshot{}, err
	}
	if profileID != nil {
		p, err := s.GetAuthProfile(ctx, a, *profileID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.RunRequestSnapshot{}, domain.Invalid("authProfileId", "auth profile not found in this workspace")
			}
			return domain.RunRequestSnapshot{}, err
		}
		if !runplan.SupportsAuth(p.Type) {
			return domain.RunRequestSnapshot{}, domain.Invalid("authProfileId", "auth type %s cannot be run", p.Type)
		}
		if p.Type != domain.AuthTypeNone {
			snap.Auth = authSnapshot(p)
		}
		// Token and login endpoints are targets too: same SSRF guard and allowlist.
		for _, u := range p.AuthURLs() {
			if _, err := s.checkTarget(ctx, q, a, u, vars); err != nil {
				return domain.RunRequestSnapshot{}, namedAuthError(p.Name, err)
			}
		}
	}

	host, err := s.checkTarget(ctx, q, a, spec.URL, vars)
	if err != nil {
		return domain.RunRequestSnapshot{}, err
	}
	snap.TargetHost = host
	if snap.AllowedHosts, err = s.allowedHosts(ctx, q, a.WorkspaceID); err != nil {
		return domain.RunRequestSnapshot{}, err
	}
	return snap, nil
}

// environmentSnapshot loads an environment as a snapshot (names of secret
// variables only) plus its non-secret variables for resolving the target URL.
func (s *Service) environmentSnapshot(ctx context.Context, a domain.Actor, envID *uint64) (*domain.EnvironmentSnapshot, map[string]string, error) {
	vars := map[string]string{}
	if envID == nil {
		return nil, vars, nil
	}
	env, err := s.GetEnvironment(ctx, a, *envID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, nil, domain.Invalid("environmentId", "environment not found in this workspace")
		}
		return nil, nil, err
	}
	es := &domain.EnvironmentSnapshot{ID: env.ID, Name: env.Name, Vars: map[string]string{}, SecretKeys: []string{}}
	for _, v := range env.Variables {
		if v.IsSecret {
			es.SecretKeys = append(es.SecretKeys, v.Key)
		} else if v.Value != nil {
			es.Vars[v.Key] = *v.Value
			vars[v.Key] = *v.Value
		}
	}
	return es, vars, nil
}

func authSnapshot(p domain.AuthProfile) *domain.AuthSnapshot {
	keys := make([]string, 0, len(p.Secrets))
	for k := range p.Secrets {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return &domain.AuthSnapshot{ProfileID: p.ID, Name: p.Name, Type: p.Type, Config: p.Config, SecretKeys: keys}
}

// checkTarget applies the target guard and, when required, the workspace
// allowlist to a URL template (resolved with the non-secret variables) and
// returns its host. It is used for the request URL and for every token and
// login URL, because all of them make the worker's k6 call out.
func (s *Service) checkTarget(ctx context.Context, q *repository.Queries, a domain.Actor, rawURL string, vars map[string]string) (string, error) {
	resolved, host, err := domain.TargetHostFor(rawURL, vars)
	if err != nil {
		return "", err
	}
	if _, err := s.runs.guard.CheckURL(ctx, resolved); err != nil {
		return "", &domain.PolicyError{Code: "target_blocked", Message: err.Error()}
	}
	if s.runs.policy.RequireAllowlist {
		if _, err := q.GetVerifiedAllowlistEntry(ctx, repository.GetVerifiedAllowlistEntryParams{WorkspaceID: a.WorkspaceID, Host: host}); err != nil {
			if repository.IsNotFound(err) {
				return "", &domain.PolicyError{Code: "target_not_allowlisted",
					Message: fmt.Sprintf("%s is not a verified host on this workspace's target allowlist", host)}
			}
			return "", fmt.Errorf("check allowlist: %w", err)
		}
	}
	return host, nil
}

func (s *Service) resolveLoad(ctx context.Context, a domain.Actor, in domain.StartRunInput) (domain.RunLoadSnapshot, error) {
	switch {
	case in.LoadProfileID != nil && in.Load != nil:
		return domain.RunLoadSnapshot{}, domain.Invalid("load", "set either loadProfileId or load, not both")
	case in.LoadProfileID != nil:
		p, err := s.GetLoadProfile(ctx, a, *in.LoadProfileID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.RunLoadSnapshot{}, domain.Invalid("loadProfileId", "load profile not found in this workspace")
			}
			return domain.RunLoadSnapshot{}, err
		}
		return domain.RunLoadSnapshot{LoadProfileID: &p.ID, Name: p.Name, Kind: p.Kind, Spec: p.Spec, Thresholds: p.Thresholds}, nil
	case in.Load != nil:
		l := *in.Load
		if l.Name == "" {
			l.Name = "ad hoc"
		}
		l.Normalize()
		if err := l.Validate(); err != nil {
			var v domain.Validator
			v.Merge("load", err)
			return domain.RunLoadSnapshot{}, v.Err()
		}
		return domain.RunLoadSnapshot{Name: l.Name, Kind: l.Kind, Spec: l.Spec, Thresholds: l.Thresholds}, nil
	}
	return domain.RunLoadSnapshot{}, domain.Invalid("load", "loadProfileId or load is required")
}

// checkQuota enforces workspace limits inside the run-creation transaction
// (the quota row lock serializes concurrent starts). Limits are never trimmed.
func checkQuota(ctx context.Context, q *repository.Queries, wsID uint64, load domain.RunLoadSnapshot, now time.Time) error {
	quota, err := q.GetQuotaForUpdate(ctx, wsID)
	if err != nil {
		return lookup(err, "workspace quota")
	}
	if peak := load.Spec.PeakVUs(); peak > int(quota.MaxVus) {
		return domain.QuotaExceeded("maxVus", int64(quota.MaxVus), int64(peak))
	}
	if d := load.Spec.TotalDurationSec(); d > int(quota.MaxDurationSec) {
		return domain.QuotaExceeded("maxDurationSec", int64(quota.MaxDurationSec), int64(d))
	}
	return checkRunCounts(ctx, q, wsID, quota, domain.RunKindLoad, now)
}

// checkRunCounts enforces the concurrency limit, which load tests and flows
// share, and the daily limit of kind.
func checkRunCounts(ctx context.Context, q *repository.Queries, wsID uint64, quota repository.WorkspaceQuota, kind domain.RunKind, now time.Time) error {
	limit, allowed := "maxRunsPerDay", int64(quota.MaxRunsPerDay)
	if kind == domain.RunKindFlow {
		limit, allowed = "maxFlowRunsPerDay", int64(quota.MaxFlowRunsPerDay)
	}
	active, err := q.CountActiveRuns(ctx, wsID)
	if err != nil {
		return fmt.Errorf("count active runs: %w", err)
	}
	if active >= int64(quota.MaxConcurrentRuns) {
		return domain.QuotaExceeded("maxConcurrentRuns", int64(quota.MaxConcurrentRuns), active+1)
	}
	midnight := now.UTC().Truncate(24 * time.Hour)
	today, err := q.CountRunsSince(ctx, repository.CountRunsSinceParams{WorkspaceID: wsID, Kind: repository.RunsKind(kind), QueuedAt: midnight})
	if err != nil {
		return fmt.Errorf("count runs today: %w", err)
	}
	if today >= allowed {
		return domain.QuotaExceeded(limit, allowed, today+1)
	}
	return nil
}

func newPublicID() string { return ulid.Make().String() }

func (s *Service) insertRun(ctx context.Context, q *repository.Queries, a domain.Actor, kind domain.RunKind, id string,
	flowID *uint64, req domain.RunRequestSnapshot, load domain.RunLoadSnapshot, envID *uint64,
) error {
	reqJSON, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("encode request snapshot: %w", err)
	}
	loadJSON, err := json.Marshal(load)
	if err != nil {
		return fmt.Errorf("encode load snapshot: %w", err)
	}
	params := repository.CreateRunParams{
		PublicID: id, Kind: repository.RunsKind(kind), WorkspaceID: a.WorkspaceID, CreatedBy: a.UserID,
		RequestID: repository.NullID(req.RequestID), FlowID: repository.NullID(flowID), EnvironmentID: repository.NullID(envID),
		LoadProfileID: repository.NullID(load.LoadProfileID), RequestSnapshot: reqJSON, LoadSnapshot: loadJSON, TargetHost: req.TargetHost,
	}
	if ds := req.Dataset; ds != nil {
		params.DatasetID = repository.NullID(&ds.ID)
		params.DatasetStrategy = repository.NullRunsDatasetStrategy{RunsDatasetStrategy: repository.RunsDatasetStrategy(ds.Strategy), Valid: true}
	}
	if err := q.CreateRun(ctx, params); err != nil {
		return fmt.Errorf("create run: %w", err)
	}
	return nil
}

// StartRun validates and queues a load test (editor).
func (s *Service) StartRun(ctx context.Context, a domain.Actor, in domain.StartRunInput) (domain.Run, error) {
	if err := s.runsReady(); err != nil {
		return domain.Run{}, err
	}
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Run{}, err
	}
	load, err := s.resolveLoad(ctx, a, in)
	if err != nil {
		return domain.Run{}, err
	}
	req, err := s.buildRequestSnapshot(ctx, a, in.RequestID, nil, in.EnvironmentID, in.DatasetUse)
	if err != nil {
		return domain.Run{}, err
	}
	id := newPublicID()
	err = s.store.Tx(ctx, func(q *repository.Queries) error {
		if err := checkQuota(ctx, q, a.WorkspaceID, load, time.Now()); err != nil {
			return err
		}
		if err := s.insertRun(ctx, q, a, domain.RunKindLoad, id, nil, req, load, in.EnvironmentID); err != nil {
			return err
		}
		return s.audit(ctx, q, a, AuditRunStart, "run", 0, map[string]any{
			"runId": id, "requestId": in.RequestID, "targetHost": req.TargetHost,
			"peakVus": load.Spec.PeakVUs(), "durationSec": load.Spec.TotalDurationSec(),
		})
	})
	if err != nil {
		return domain.Run{}, err
	}
	if err := s.runs.queue.Enqueue(ctx, domain.RunKindLoad, id); err != nil {
		// Not fatal: the reaper re-enqueues runs that stay queued.
		s.logger.WarnContext(ctx, "enqueue failed; the reaper will retry", "run_id", id, "error", err)
	}
	return s.GetRun(ctx, a, id)
}

// SendRequest executes one iteration through the engine and waits for the
// result (editor). It is stored as a run of kind debug but does not count
// against quotas.
func (s *Service) SendRequest(ctx context.Context, a domain.Actor, requestID uint64, in domain.SendInput) (domain.DebugResult, error) {
	if err := s.runsReady(); err != nil {
		return domain.DebugResult{}, err
	}
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.DebugResult{}, err
	}
	req, err := s.buildRequestSnapshot(ctx, a, requestID, in.Request, in.EnvironmentID, in.DatasetUse)
	if err != nil {
		return domain.DebugResult{}, err
	}
	if in.LiteralBody {
		if b := req.Request.BodyType; b != domain.BodyJSON && b != domain.BodyRaw {
			return domain.DebugResult{}, domain.Invalid("literalBody", "needs a json or raw body")
		}
		req.LiteralBody = true
	}
	return s.runDebug(ctx, a, req, in.EnvironmentID, nil)
}

// runDebug stores a debug run for snap, queues it and waits for the worker's
// result. audit, when set, runs in the same transaction as the insert.
func (s *Service) runDebug(ctx context.Context, a domain.Actor, snap domain.RunRequestSnapshot, envID *uint64, audit func(q *repository.Queries) error) (domain.DebugResult, error) {
	id := newPublicID()
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		if err := s.insertRun(ctx, q, a, domain.RunKindDebug, id, nil, snap, domain.RunLoadSnapshot{Thresholds: []domain.Threshold{}}, envID); err != nil {
			return err
		}
		if audit != nil {
			return audit(q)
		}
		return nil
	})
	if err != nil {
		return domain.DebugResult{}, err
	}
	if err := s.runs.queue.Enqueue(ctx, domain.RunKindDebug, id); err != nil {
		return domain.DebugResult{}, fmt.Errorf("enqueue debug send: %w", err)
	}
	raw, err := s.runs.queue.WaitDebugResult(ctx, id, s.runs.policy.DebugTimeout+15*time.Second)
	if err != nil {
		// Nobody picked it up (or it hung): make sure it does not run later.
		_, _ = s.store.AbortQueuedRun(context.WithoutCancel(ctx), repository.AbortQueuedRunParams{PublicID: id, WorkspaceID: a.WorkspaceID})
		return domain.DebugResult{}, &domain.UnavailableError{Code: "debug_timeout",
			Message: "the request did not complete in time; check that a worker is running (see /api/v1/health)"}
	}
	var res domain.DebugResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return domain.DebugResult{}, fmt.Errorf("decode debug result: %w", err)
	}
	return res, nil
}

func toRun(r repository.Run, withDetail bool) (domain.Run, error) {
	out := domain.Run{
		ID: r.PublicID, Kind: domain.RunKind(r.Kind), Status: domain.RunStatus(r.Status),
		RequestID: repository.IDPtr(r.RequestID), FlowID: repository.IDPtr(r.FlowID), EnvironmentID: repository.IDPtr(r.EnvironmentID),
		LoadProfileID: repository.IDPtr(r.LoadProfileID), TargetHost: r.TargetHost, Error: r.ErrorMessage.String,
		CreatedBy: r.CreatedBy, QueuedAt: r.QueuedAt, AbortRequested: r.AbortRequestedAt.Valid, LogLinesDropped: r.LogLinesDropped,
	}
	if r.K6ExitCode.Valid {
		c := int(r.K6ExitCode.Int16)
		out.ExitCode = &c
	}
	if r.StartedAt.Valid {
		t := r.StartedAt.Time
		out.StartedAt = &t
	}
	if r.FinishedAt.Valid {
		t := r.FinishedAt.Time
		out.FinishedAt = &t
	}
	var req domain.RunRequestSnapshot
	if err := json.Unmarshal(r.RequestSnapshot, &req); err != nil {
		return domain.Run{}, fmt.Errorf("decode request snapshot of %s: %w", r.PublicID, err)
	}
	out.RequestName = req.Request.Name
	// The load snapshot is small and non-secret; lists show its name and kind.
	if out.Kind != domain.RunKindFlow && len(r.LoadSnapshot) > 0 && string(r.LoadSnapshot) != "null" {
		var load domain.RunLoadSnapshot
		if err := json.Unmarshal(r.LoadSnapshot, &load); err != nil {
			return domain.Run{}, fmt.Errorf("decode load snapshot of %s: %w", r.PublicID, err)
		}
		out.Load = &load
	}
	if withDetail {
		out.Request = &req
	}
	return out, nil
}

// GetRun returns a run with its snapshots and, once finished, its summary.
func (s *Service) GetRun(ctx context.Context, a domain.Actor, publicID string) (domain.Run, error) {
	row, err := s.store.GetRun(ctx, repository.GetRunParams{PublicID: publicID, WorkspaceID: a.WorkspaceID})
	if err != nil {
		return domain.Run{}, lookup(err, "run")
	}
	run, err := toRun(row, true)
	if err != nil {
		return domain.Run{}, err
	}
	sum, err := s.store.GetRunSummary(ctx, row.ID)
	switch {
	case err == nil:
		rs := fromSummaryRow(sum)
		run.Summary = &rs
	case !repository.IsNotFound(err):
		return domain.Run{}, fmt.Errorf("load summary: %w", err)
	}
	runs := []domain.Run{run}
	if err := s.attachStepCounts(ctx, runs, []uint64{row.ID}); err != nil {
		return domain.Run{}, err
	}
	return runs[0], nil
}

// RunFilter narrows ListRuns and ListRunsPage.
type RunFilter struct {
	Kind      domain.RunKind
	Status    domain.RunStatus
	RequestID *uint64
	FlowID    *uint64
	Before    uint64 // internal id cursor (exclusive); 0 = newest
	Limit     int
}

const (
	// MaxRunsPage is the largest page of runs a list returns.
	MaxRunsPage = 100
	// MaxRunPageNumber bounds page numbers, so an offset never overflows.
	MaxRunPageNumber = 1_000_000
	// MaxRunsDeleted is how many runs one delete request may remove.
	MaxRunsDeleted = 100
)

// runFilterParams validates f (filling defaults) and returns the shared query arguments.
func runFilterParams(f *RunFilter) (repository.NullRunsStatus, error) {
	if f.Kind == "" {
		f.Kind = domain.RunKindLoad
	}
	if f.Kind != domain.RunKindLoad && f.Kind != domain.RunKindDebug && f.Kind != domain.RunKindFlow {
		return repository.NullRunsStatus{}, domain.Invalid("kind", "must be load, debug or flow")
	}
	if f.Limit <= 0 || f.Limit > MaxRunsPage {
		f.Limit = 50
	}
	if f.Status == "" {
		return repository.NullRunsStatus{}, nil
	}
	st := repository.RunsStatus(f.Status)
	if !st.Valid() {
		return repository.NullRunsStatus{}, domain.Invalid("status", "unknown status %q", f.Status)
	}
	return repository.NullRunsStatus{RunsStatus: st, Valid: true}, nil
}

// ListRuns returns runs newest first (snapshots omitted), and the cursor for the next page
// (0 when there is none).
func (s *Service) ListRuns(ctx context.Context, a domain.Actor, f RunFilter) ([]domain.Run, uint64, error) {
	status, err := runFilterParams(&f)
	if err != nil {
		return nil, 0, err
	}
	if f.Before == 0 {
		f.Before = ^uint64(0)
	}
	rows, err := s.store.ListRuns(ctx, repository.ListRunsParams{WorkspaceID: a.WorkspaceID, Kind: repository.RunsKind(f.Kind),
		Status: status, RequestID: repository.NullID(f.RequestID), FlowID: repository.NullID(f.FlowID), BeforeID: f.Before, Limit: int32(f.Limit)}) //nolint:gosec // bounded above
	if err != nil {
		return nil, 0, fmt.Errorf("list runs: %w", err)
	}
	out, err := s.withSummaries(ctx, rows)
	if err != nil {
		return nil, 0, err
	}
	var next uint64
	if len(rows) == f.Limit {
		next = rows[len(rows)-1].ID
	}
	return out, next, nil
}

// ListRunsPage returns page `page` (1-based, f.Limit runs per page) newest first, and how many
// runs match the filter in total.
func (s *Service) ListRunsPage(ctx context.Context, a domain.Actor, f RunFilter, page int) ([]domain.Run, int64, error) {
	status, err := runFilterParams(&f)
	if err != nil {
		return nil, 0, err
	}
	if page < 1 || page > MaxRunPageNumber {
		return nil, 0, domain.Invalid("page", "must be between 1 and %d", MaxRunPageNumber)
	}
	kind, reqID, flowID := repository.RunsKind(f.Kind), repository.NullID(f.RequestID), repository.NullID(f.FlowID)
	total, err := s.store.CountRuns(ctx, repository.CountRunsParams{WorkspaceID: a.WorkspaceID, Kind: kind, Status: status, RequestID: reqID, FlowID: flowID})
	if err != nil {
		return nil, 0, fmt.Errorf("count runs: %w", err)
	}
	rows, err := s.store.ListRunsPage(ctx, repository.ListRunsPageParams{WorkspaceID: a.WorkspaceID, Kind: kind, Status: status,
		RequestID: reqID, FlowID: flowID, Limit: int32(f.Limit), Offset: int32((page - 1) * f.Limit)}) //nolint:gosec // both bounded above
	if err != nil {
		return nil, 0, fmt.Errorf("list runs: %w", err)
	}
	out, err := s.withSummaries(ctx, rows)
	return out, total, err
}

// withSummaries converts rows to runs and attaches their summaries (one query).
func (s *Service) withSummaries(ctx context.Context, rows []repository.Run) ([]domain.Run, error) {
	out := make([]domain.Run, 0, len(rows))
	ids := make([]uint64, 0, len(rows))
	for _, r := range rows {
		run, err := toRun(r, false)
		if err != nil {
			return nil, err
		}
		out = append(out, run)
		ids = append(ids, r.ID)
	}
	if len(ids) == 0 {
		return out, nil
	}
	sums, err := s.store.ListRunSummaries(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list run summaries: %w", err)
	}
	byRun := make(map[uint64]domain.RunSummary, len(sums))
	for _, sum := range sums {
		byRun[sum.RunID] = fromSummaryRow(sum)
	}
	for i, id := range ids {
		if sum, ok := byRun[id]; ok {
			out[i].Summary = &sum
		}
	}
	if err := s.attachStepCounts(ctx, out, ids); err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteRuns removes finished runs with their summaries, metrics, logs and steps (editor). It deletes
// all of them or none: an unknown id is not found, and a run that is still queued or running is
// a conflict (abort it first).
func (s *Service) DeleteRuns(ctx context.Context, a domain.Actor, publicIDs []string) (int, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return 0, err
	}
	ids := make([]string, 0, len(publicIDs))
	seen := make(map[string]bool, len(publicIDs))
	for _, id := range publicIDs {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 || len(ids) > MaxRunsDeleted {
		return 0, domain.Invalid("ids", "must list between 1 and %d runs", MaxRunsDeleted)
	}
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		for _, id := range ids {
			row, err := q.GetRun(ctx, repository.GetRunParams{PublicID: id, WorkspaceID: a.WorkspaceID})
			if err != nil {
				return lookup(err, "run")
			}
			if !domain.RunStatus(row.Status).Terminal() {
				return domain.Conflict("run %s is still %s; abort it before deleting it", id, row.Status)
			}
			n, err := q.DeleteFinishedRun(ctx, repository.DeleteFinishedRunParams{PublicID: id, WorkspaceID: a.WorkspaceID})
			if err != nil {
				return fmt.Errorf("delete run: %w", err)
			}
			if n == 0 {
				return domain.Conflict("run %s could not be deleted", id)
			}
		}
		return s.audit(ctx, q, a, AuditRunDelete, "run", 0, map[string]any{"runIds": ids})
	})
	if err != nil {
		return 0, err
	}
	return len(ids), nil
}

func (s *Service) runRow(ctx context.Context, a domain.Actor, publicID string) (repository.Run, error) {
	row, err := s.store.GetRun(ctx, repository.GetRunParams{PublicID: publicID, WorkspaceID: a.WorkspaceID})
	if err != nil {
		return repository.Run{}, lookup(err, "run")
	}
	return row, nil
}

func toSample(m repository.RunMetric) domain.MetricSample {
	f := func(s string) float64 {
		var v float64
		_, _ = fmt.Sscan(s, &v)
		return v
	}
	out := domain.MetricSample{T: m.TOffsetS, VUs: m.Vus, Requests: m.Requests, Failed: m.Failed, RPS: f(m.Rps),
		AvgMs: f(m.AvgMs), P95Ms: f(m.P95Ms), ErrorRate: f(m.ErrorRate), ChecksPassed: m.ChecksPassed,
		ChecksFailed: m.ChecksFailed, DataSent: m.DataSent, DataReceived: m.DataRecv}
	if m.StatusCodes.Valid() {
		_ = json.Unmarshal(m.StatusCodes, &out.StatusCodes)
	}
	return out
}

// RunMetrics returns a run's per-second samples.
func (s *Service) RunMetrics(ctx context.Context, a domain.Actor, publicID string) ([]domain.MetricSample, error) {
	row, err := s.runRow(ctx, a, publicID)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.ListRunMetrics(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("list metrics: %w", err)
	}
	out := make([]domain.MetricSample, len(rows))
	for i, m := range rows {
		out[i] = toSample(m)
	}
	return out, nil
}

// RunLogs returns captured log lines after seq (masked at capture time).
func (s *Service) RunLogs(ctx context.Context, a domain.Actor, publicID string, after uint32, limit int) ([]domain.RunLog, error) {
	row, err := s.runRow(ctx, a, publicID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.store.ListRunLogs(ctx, repository.ListRunLogsParams{RunID: row.ID, Seq: after, Limit: int32(limit)}) //nolint:gosec // bounded
	if err != nil {
		return nil, fmt.Errorf("list logs: %w", err)
	}
	out := make([]domain.RunLog, len(rows))
	for i, r := range rows {
		out[i] = domain.RunLog{Seq: r.Seq, TOffsetMs: r.TOffsetMs, Level: string(r.Level), Source: string(r.Source), Message: r.Message}
	}
	return out, nil
}

// AbortRun stops a queued or running run (editor).
func (s *Service) AbortRun(ctx context.Context, a domain.Actor, publicID string) (domain.Run, error) {
	if s.runs == nil {
		return domain.Run{}, errors.New("run execution is not configured")
	}
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Run{}, err
	}
	row, err := s.runRow(ctx, a, publicID)
	if err != nil {
		return domain.Run{}, err
	}
	if domain.RunStatus(row.Status).Terminal() {
		return domain.Run{}, domain.Conflict("run already finished with status %s", row.Status)
	}
	var queued, running int64
	err = s.store.Tx(ctx, func(q *repository.Queries) error {
		var err error
		if queued, err = q.AbortQueuedRun(ctx, repository.AbortQueuedRunParams{PublicID: publicID, WorkspaceID: a.WorkspaceID}); err != nil {
			return fmt.Errorf("abort queued run: %w", err)
		}
		if queued == 0 {
			if running, err = q.RequestRunAbort(ctx, repository.RequestRunAbortParams{PublicID: publicID, WorkspaceID: a.WorkspaceID}); err != nil {
				return fmt.Errorf("request abort: %w", err)
			}
		}
		if queued == 0 && running == 0 {
			return domain.Conflict("run already finished")
		}
		return s.audit(ctx, q, a, AuditRunAbort, "run", 0, map[string]any{"runId": publicID})
	})
	if err != nil {
		return domain.Run{}, err
	}
	if running > 0 {
		if err := s.runs.queue.SendControl(ctx, publicID, "abort"); err != nil {
			// The worker also polls abort_requested_at on every heartbeat.
			s.logger.WarnContext(ctx, "abort signal not published; worker will notice on heartbeat", "run_id", publicID, "error", err)
		}
	}
	run, err := s.GetRun(ctx, a, publicID)
	if err != nil {
		return domain.Run{}, err
	}
	if queued > 0 {
		_ = s.runs.queue.Publish(ctx, publicID, domain.RunEvent{Type: "status", Run: &run})
	}
	return run, nil
}

// nullString maps "" to NULL.
func nullString(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }
