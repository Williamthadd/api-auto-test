package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository/dbtypes"
)

// Methods in this file serve the worker. They address runs by public id
// without an Actor: the worker is trusted and only acts on runs it claimed.

// RunJob is a claimed run with the secrets it needs. Secret values must only
// be passed to k6 as environment variables and to the redactor.
type RunJob struct {
	RunID       uint64
	PublicID    string
	Kind        domain.RunKind
	WorkspaceID uint64
	Request     domain.RunRequestSnapshot
	Load        domain.RunLoadSnapshot
	EnvSecrets  map[string]string
	AuthSecrets map[string]string
	// Flow and FlowAuthSecrets (by auth profile id) are set for flow runs, whose
	// Request only carries the environment and allowed hosts shared by all steps.
	Flow            *domain.FlowRunSnapshot
	FlowAuthSecrets map[uint64]map[string]string
	// DatasetRows is dataset.json (an array of row objects) when the run uses a dataset.
	DatasetRows []byte
	// DatasetSecrets are the values of credential-like dataset columns, to be masked in output.
	DatasetSecrets []string
}

// maxDatasetSecrets bounds how many dataset values are handed to the redactor.
const maxDatasetSecrets = 20000

func pick(all map[string]string, keys []string) map[string]string {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := all[k]; ok {
			out[k] = v
		}
	}
	return out
}

// ClaimRun atomically moves a queued run to running for workerID. It returns
// (nil, nil) when the run is no longer queued (aborted, or claimed by
// another worker). Secrets are decrypted here, just before execution.
func (s *Service) ClaimRun(ctx context.Context, publicID, workerID string) (*RunJob, error) {
	n, err := s.store.ClaimRun(ctx, repository.ClaimRunParams{RunnerRef: nullString(workerID), PublicID: publicID})
	if err != nil {
		return nil, fmt.Errorf("claim run: %w", err)
	}
	if n == 0 {
		return nil, nil
	}
	row, err := s.store.GetRunByPublicID(ctx, publicID)
	if err != nil {
		return nil, fmt.Errorf("load run: %w", err)
	}
	job := &RunJob{RunID: row.ID, PublicID: row.PublicID, Kind: domain.RunKind(row.Kind), WorkspaceID: row.WorkspaceID}
	if err := json.Unmarshal(row.RequestSnapshot, &job.Request); err != nil {
		return job, fmt.Errorf("decode request snapshot: %w", err)
	}
	if err := json.Unmarshal(row.LoadSnapshot, &job.Load); err != nil {
		return job, fmt.Errorf("decode load snapshot: %w", err)
	}
	if e := job.Request.Environment; e != nil && len(e.SecretKeys) > 0 {
		_, vals, err := s.EnvironmentValues(ctx, row.WorkspaceID, e.ID)
		if err != nil {
			return job, fmt.Errorf("environment %q is no longer available: %w", e.Name, err)
		}
		job.EnvSecrets = pick(vals, e.SecretKeys)
	}
	if job.AuthSecrets, err = s.runAuthSecrets(ctx, row.WorkspaceID, job.Request.Auth); err != nil {
		return job, err
	}
	if job.Kind == domain.RunKindFlow {
		if err := s.loadRunFlow(ctx, job); err != nil {
			return job, err
		}
	}
	if ds := job.Request.Dataset; ds != nil {
		if err := s.loadDataset(ctx, job, ds); err != nil {
			return job, err
		}
	}
	return job, nil
}

// runAuthSecrets decrypts the secrets of a snapshotted auth profile.
func (s *Service) runAuthSecrets(ctx context.Context, wsID uint64, a *domain.AuthSnapshot) (map[string]string, error) {
	if a == nil || len(a.SecretKeys) == 0 {
		return nil, nil
	}
	vals, err := s.AuthProfileSecretValues(ctx, wsID, a.ProfileID)
	if err != nil {
		return nil, fmt.Errorf("auth profile %q is no longer available: %w", a.Name, err)
	}
	out := pick(vals, a.SecretKeys)
	for _, k := range a.SecretKeys {
		if _, ok := out[k]; !ok {
			return nil, fmt.Errorf("auth profile %q lost its secret %q", a.Name, k)
		}
	}
	return out, nil
}

// loadRunFlow loads the steps of a flow run and the secrets of every auth
// profile they use.
func (s *Service) loadRunFlow(ctx context.Context, job *RunJob) error {
	raw, err := s.store.GetRunFlow(ctx, job.RunID)
	if err != nil {
		return fmt.Errorf("load flow snapshot: %w", err)
	}
	job.Flow, job.FlowAuthSecrets = &domain.FlowRunSnapshot{}, map[uint64]map[string]string{}
	if err := json.Unmarshal(raw, job.Flow); err != nil {
		return fmt.Errorf("decode flow snapshot: %w", err)
	}
	for _, st := range job.Flow.Steps {
		if st.Auth == nil || job.FlowAuthSecrets[st.Auth.ProfileID] != nil {
			continue
		}
		secrets, err := s.runAuthSecrets(ctx, job.WorkspaceID, st.Auth)
		if err != nil {
			return err
		}
		if secrets == nil {
			secrets = map[string]string{}
		}
		job.FlowAuthSecrets[st.Auth.ProfileID] = secrets
	}
	return nil
}

// RecordStep stores the state of one step of a flow run (already masked and
// size-limited by the worker). detail is nil while the step is running.
func (s *Service) RecordStep(ctx context.Context, runID uint64, step domain.RunStep, detail *domain.StepDetail) error {
	params := repository.UpdateRunStepParams{
		Status: repository.RunStepsStatus(step.Status), Attempts: step.Attempts, DurationMs: step.DurationMs,
		ErrorMessage: nullString(cutText(step.Error, 1024)), RunID: runID, Seq: step.Seq,
	}
	if c := step.HTTPStatus; c != nil && *c >= 0 && *c < 1000 {
		params.HttpStatus = sql.NullInt16{Int16: int16(*c), Valid: true} //nolint:gosec // bounded
	}
	if detail != nil {
		b, err := json.Marshal(detail)
		if err != nil {
			return fmt.Errorf("encode step detail: %w", err)
		}
		params.Detail = b
	}
	if err := s.store.UpdateRunStep(ctx, params); err != nil {
		return fmt.Errorf("store step: %w", err)
	}
	return nil
}

// cutText shortens s to at most limit bytes without splitting a character.
func cutText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	end := limit - len("...")
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + "..."
}

// loadDataset decrypts the run's dataset and prepares what the engine and the
// redactor need. The rows end up in the isolated run directory, which is
// removed when the run ends.
func (s *Service) loadDataset(ctx context.Context, job *RunJob, ds *domain.DatasetSnapshot) error {
	data, err := s.DatasetContent(ctx, job.WorkspaceID, ds.ID)
	if err != nil {
		return fmt.Errorf("dataset %q is no longer available: %w", ds.Name, err)
	}
	format, err := domain.DetectDatasetFormat("", "", data)
	if err != nil {
		return fmt.Errorf("dataset %q: %w", ds.Name, err)
	}
	rows, parsed, err := domain.DatasetRows(format, data)
	if err != nil {
		return fmt.Errorf("dataset %q: %w", ds.Name, err)
	}
	if job.DatasetRows, err = marshalRows(rows); err != nil {
		return fmt.Errorf("encode dataset %q: %w", ds.Name, err)
	}
	seen := map[string]bool{}
	for _, col := range domain.SensitiveColumns(parsed.Columns) {
		for _, r := range rows {
			v, ok := r[col]
			if !ok || v == nil {
				continue
			}
			if str := fmt.Sprint(v); str != "" && !seen[str] && len(seen) < maxDatasetSecrets {
				seen[str] = true
				job.DatasetSecrets = append(job.DatasetSecrets, str)
			}
		}
	}
	return nil
}

// HeartbeatRun records worker liveness and reports whether an abort was requested.
func (s *Service) HeartbeatRun(ctx context.Context, publicID string) (abortRequested bool, err error) {
	if err := s.store.HeartbeatRun(ctx, publicID); err != nil {
		return false, fmt.Errorf("heartbeat: %w", err)
	}
	row, err := s.store.GetRunByPublicID(ctx, publicID)
	if err != nil {
		return false, fmt.Errorf("load run: %w", err)
	}
	return row.AbortRequestedAt.Valid, nil
}

func dec(f float64, places int) string { return strconv.FormatFloat(f, 'f', places, 64) }

// RecordMetrics stores per-second samples.
func (s *Service) RecordMetrics(ctx context.Context, runID uint64, samples []domain.MetricSample) error {
	for _, m := range samples {
		var codes dbtypes.NullJSON
		if len(m.StatusCodes) > 0 {
			b, err := json.Marshal(m.StatusCodes)
			if err != nil {
				return err
			}
			codes = b
		}
		if err := s.store.InsertRunMetric(ctx, repository.InsertRunMetricParams{
			RunID: runID, TOffsetS: m.T, Vus: m.VUs, Requests: m.Requests, Failed: m.Failed,
			Rps: dec(m.RPS, 2), AvgMs: dec(m.AvgMs, 3), P95Ms: dec(m.P95Ms, 3), ErrorRate: dec(m.ErrorRate, 5),
			ChecksPassed: m.ChecksPassed, ChecksFailed: m.ChecksFailed, DataSent: m.DataSent, DataRecv: m.DataReceived,
			StatusCodes: codes,
		}); err != nil {
			return fmt.Errorf("insert metric: %w", err)
		}
	}
	return nil
}

// RecordLogs stores captured log lines (already masked and bounded by the worker).
func (s *Service) RecordLogs(ctx context.Context, runID uint64, logs []domain.RunLog) error {
	for _, l := range logs {
		level := repository.RunLogsLevel(l.Level)
		if !level.Valid() {
			level = repository.RunLogsLevelInfo
		}
		source := repository.RunLogsSource(l.Source)
		if !source.Valid() {
			source = repository.RunLogsSourceScript
		}
		msg := l.Message
		if len(msg) > 4096 {
			msg = msg[:4093] + "..."
		}
		if err := s.store.InsertRunLog(ctx, repository.InsertRunLogParams{
			RunID: runID, Seq: l.Seq, TOffsetMs: l.TOffsetMs, Level: level, Source: source, Message: msg,
		}); err != nil {
			return fmt.Errorf("insert log: %w", err)
		}
	}
	return nil
}

// RunOutcome is how a run ended.
type RunOutcome struct {
	Status          domain.RunStatus
	ExitCode        *int
	Error           string // already masked
	Summary         *domain.RunSummary
	RawSummary      json.RawMessage // k6's handleSummary data
	LogLinesDropped uint32
}

func toSummaryParams(runID uint64, s domain.RunSummary, raw json.RawMessage) (repository.UpsertRunSummaryParams, error) {
	enc := func(v any) (dbtypes.NullJSON, error) {
		b, err := json.Marshal(v)
		return b, err
	}
	th, err := enc(s.Thresholds)
	if err != nil {
		return repository.UpsertRunSummaryParams{}, err
	}
	checks, err := enc(s.Checks)
	if err != nil {
		return repository.UpsertRunSummaryParams{}, err
	}
	codes, err := enc(s.StatusCodes)
	if err != nil {
		return repository.UpsertRunSummaryParams{}, err
	}
	return repository.UpsertRunSummaryParams{
		RunID: runID, TotalRequests: s.TotalRequests, FailedRequests: s.FailedRequests,
		ErrorRate: dec(s.ErrorRate, 5), AvgRps: dec(s.AvgRPS, 2), MaxVus: s.MaxVUs,
		DurAvgMs: dec(s.Duration.Avg, 3), DurP50Ms: dec(s.Duration.P50, 3), DurP90Ms: dec(s.Duration.P90, 3),
		DurP95Ms: dec(s.Duration.P95, 3), DurP99Ms: dec(s.Duration.P99, 3), DurMaxMs: dec(s.Duration.Max, 3),
		DataSentBytes: s.DataSent, DataRecvBytes: s.DataReceived, ScriptErrors: s.ScriptErrors,
		ThresholdsResult: th, Checks: checks, StatusCodes: codes, RawSummary: dbtypes.NullJSON(raw),
	}, nil
}

func fromSummaryRow(r repository.RunSummary) domain.RunSummary {
	f := func(s string) float64 {
		v, _ := strconv.ParseFloat(s, 64)
		return v
	}
	out := domain.RunSummary{
		TotalRequests: r.TotalRequests, FailedRequests: r.FailedRequests, ErrorRate: f(r.ErrorRate), AvgRPS: f(r.AvgRps),
		MaxVUs: r.MaxVus, DataSent: r.DataSentBytes, DataReceived: r.DataRecvBytes, ScriptErrors: r.ScriptErrors,
		Duration:   domain.DurationStats{Avg: f(r.DurAvgMs), P50: f(r.DurP50Ms), P90: f(r.DurP90Ms), P95: f(r.DurP95Ms), P99: f(r.DurP99Ms), Max: f(r.DurMaxMs)},
		Thresholds: []domain.ThresholdResult{}, Checks: []domain.CheckResult{}, StatusCodes: map[string]uint64{},
	}
	if r.ThresholdsResult.Valid() {
		_ = json.Unmarshal(r.ThresholdsResult, &out.Thresholds)
	}
	if r.Checks.Valid() {
		_ = json.Unmarshal(r.Checks, &out.Checks)
	}
	if r.StatusCodes.Valid() {
		_ = json.Unmarshal(r.StatusCodes, &out.StatusCodes)
	}
	return out
}

// FinishRun stores the summary and terminal status of a running run.
func (s *Service) FinishRun(ctx context.Context, job *RunJob, out RunOutcome) (domain.Run, error) {
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		if out.Summary != nil {
			params, err := toSummaryParams(job.RunID, *out.Summary, out.RawSummary)
			if err != nil {
				return fmt.Errorf("encode summary: %w", err)
			}
			if err := q.UpsertRunSummary(ctx, params); err != nil {
				return fmt.Errorf("store summary: %w", err)
			}
		}
		var code sql.NullInt16
		if out.ExitCode != nil {
			code = sql.NullInt16{Int16: int16(min(max(*out.ExitCode, -32768), 32767)), Valid: true} //nolint:gosec // clamped
		}
		_, err := q.FinishRun(ctx, repository.FinishRunParams{
			Status: repository.RunsStatus(out.Status), K6ExitCode: code, ErrorMessage: nullString(cutText(out.Error, 1024)),
			LogLinesDropped: out.LogLinesDropped, PublicID: job.PublicID,
		})
		if err != nil {
			return fmt.Errorf("finish run: %w", err)
		}
		return nil
	})
	if err != nil {
		return domain.Run{}, err
	}
	row, err := s.store.GetRunByPublicID(ctx, job.PublicID)
	if err != nil {
		return domain.Run{}, fmt.Errorf("reload run: %w", err)
	}
	run, err := toRun(row, false)
	if err != nil {
		return domain.Run{}, err
	}
	if out.Summary != nil {
		run.Summary = out.Summary
	}
	runs := []domain.Run{run}
	if err := s.attachStepCounts(ctx, runs, []uint64{row.ID}); err != nil {
		return domain.Run{}, err
	}
	return runs[0], nil
}

// QueuedRun identifies a run waiting in the queue.
type QueuedRun struct {
	PublicID string
	Kind     domain.RunKind
}

// ReapRuns fails running runs whose worker stopped heartbeating before
// staleBefore and returns queued runs older than queuedBefore so they can be
// re-enqueued (lost queue entries; duplicates are harmless).
func (s *Service) ReapRuns(ctx context.Context, staleBefore, queuedBefore time.Time) (int64, []QueuedRun, error) {
	failed, err := s.store.FailStaleRuns(ctx, sql.NullTime{Time: staleBefore, Valid: true})
	if err != nil {
		return 0, nil, fmt.Errorf("fail stale runs: %w", err)
	}
	rows, err := s.store.ListQueuedBefore(ctx, queuedBefore)
	if err != nil {
		return failed, nil, fmt.Errorf("list queued runs: %w", err)
	}
	out := make([]QueuedRun, 0, len(rows))
	for _, r := range rows {
		out = append(out, QueuedRun{PublicID: r.PublicID, Kind: domain.RunKind(r.Kind)})
	}
	slices.SortFunc(out, func(a, b QueuedRun) int {
		if a.PublicID < b.PublicID {
			return -1
		}
		return 1
	})
	return failed, out, nil
}
