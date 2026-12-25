// Package worker executes queued runs: it claims a run, prepares an
// isolated run directory, runs k6 through a runner.Runner, streams
// per-second metrics, and stores the outcome.
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/k6out"
	"github.com/williamthadd/api-auto-test/apps/api/internal/queue"
	"github.com/williamthadd/api-auto-test/apps/api/internal/redact"
	"github.com/williamthadd/api-auto-test/apps/api/internal/runner"
	"github.com/williamthadd/api-auto-test/apps/api/internal/runplan"
	"github.com/williamthadd/api-auto-test/apps/api/internal/scriptcheck"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
)

// Config tunes a worker.
type Config struct {
	ID             string
	LoadSlots      int
	DebugSlots     int
	FlowSlots      int
	WorkDir        string // parent of per-run directories
	EngineDir      string // k6/engine
	BlockedCIDRs   []string
	LoopbackIP     string // where k6 connects for localhost targets; empty = this machine
	Limits         domain.Limits
	DebugTimeout   time.Duration
	MaxRunDuration time.Duration
	UserAgent      string
	HeartbeatEvery time.Duration // run heartbeat (default 5s)
	StaleAfter     time.Duration // reaper: running runs without heartbeat (default 60s)
	ReapEvery      time.Duration // reaper interval (default 30s)
	RequeueAfter   time.Duration // reaper: re-enqueue queued runs older than this (default 30s)
}

// Worker runs jobs from the queue.
type Worker struct {
	cfg    Config
	svc    *service.Service
	q      *queue.Queue
	runner runner.Runner
	logger *slog.Logger
}

// New returns a worker.
func New(cfg Config, svc *service.Service, q *queue.Queue, r runner.Runner, logger *slog.Logger) *Worker {
	if cfg.HeartbeatEvery <= 0 {
		cfg.HeartbeatEvery = 5 * time.Second
	}
	if cfg.StaleAfter <= 0 {
		cfg.StaleAfter = 60 * time.Second
	}
	if cfg.ReapEvery <= 0 {
		cfg.ReapEvery = 30 * time.Second
	}
	if cfg.RequeueAfter <= 0 {
		cfg.RequeueAfter = 30 * time.Second
	}
	return &Worker{cfg: cfg, svc: svc, q: q, runner: r, logger: logger.With("worker_id", cfg.ID)}
}

// Run processes jobs until ctx is cancelled. Runs in progress are stopped
// and recorded as errors ("worker shut down").
func (w *Worker) Run(ctx context.Context) error {
	if err := os.MkdirAll(w.cfg.WorkDir, 0o700); err != nil {
		return fmt.Errorf("create work dir: %w", err)
	}
	for _, f := range []string{runplan.EntryFile, runplan.FlowFile} {
		if _, err := os.Stat(filepath.Join(w.cfg.EngineDir, f)); err != nil {
			return fmt.Errorf("engine not found in %s (set ENGINE_DIR): %w", w.cfg.EngineDir, err)
		}
	}
	var wg sync.WaitGroup
	for range max(w.cfg.LoadSlots, 1) {
		wg.Go(func() { w.loop(ctx, domain.RunKindLoad) })
	}
	for range max(w.cfg.DebugSlots, 1) {
		wg.Go(func() { w.loop(ctx, domain.RunKindDebug) })
	}
	for range max(w.cfg.FlowSlots, 1) {
		wg.Go(func() { w.loop(ctx, domain.RunKindFlow) })
	}
	wg.Go(func() { w.reap(ctx) })
	wg.Wait()
	return nil
}

func (w *Worker) loop(ctx context.Context, kind domain.RunKind) {
	for ctx.Err() == nil {
		id, err := w.q.Dequeue(ctx, kind, 2*time.Second)
		if errors.Is(err, queue.ErrTimeout) {
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			w.logger.Warn("dequeue failed", "kind", kind, "error", err)
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
			continue
		}
		w.Process(ctx, id)
	}
}

func (w *Worker) reap(ctx context.Context) {
	t := time.NewTicker(w.cfg.ReapEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := time.Now()
		failed, queued, err := w.svc.ReapRuns(ctx, now.Add(-w.cfg.StaleAfter), now.Add(-w.cfg.RequeueAfter))
		if err != nil {
			w.logger.Warn("reaper failed", "error", err)
			continue
		}
		if failed > 0 {
			w.logger.Warn("failed runs whose worker stopped responding", "count", failed)
		}
		for _, r := range queued {
			_ = w.q.Enqueue(ctx, r.Kind, r.PublicID)
		}
	}
}

// Process claims and executes one run. Exported for tests.
func (w *Worker) Process(ctx context.Context, publicID string) {
	job, err := w.svc.ClaimRun(ctx, publicID, w.cfg.ID)
	if job == nil && err == nil {
		return // aborted or claimed elsewhere
	}
	log := w.logger.With("run_id", publicID)
	var out service.RunOutcome
	var debug *domain.DebugResult
	if err != nil {
		log.Warn("run could not be prepared", "error", err)
		out = service.RunOutcome{Status: domain.RunError, Error: err.Error()}
		if job == nil {
			return
		}
	} else {
		log.Info("run started", "kind", job.Kind, "target", job.Request.TargetHost)
		w.publishStatus(ctx, job, domain.RunRunning)
		out, debug = w.execute(ctx, job)
	}
	finished, ferr := w.svc.FinishRun(context.WithoutCancel(ctx), job, out)
	if ferr != nil {
		log.Error("could not record run outcome", "error", ferr)
	} else {
		_ = w.q.Publish(context.WithoutCancel(ctx), publicID, domain.RunEvent{Type: "status", Run: &finished})
	}
	log.Info("run finished", "status", out.Status, "error", out.Error)
	if job.Kind == domain.RunKindDebug {
		if debug == nil {
			debug = &domain.DebugResult{Checks: []domain.DebugCheck{}, Logs: []string{}, Warnings: []string{}}
		}
		debug.RunID, debug.Status = publicID, out.Status
		if debug.Error == "" && out.Status == domain.RunError {
			debug.Error = out.Error
		}
		b, _ := json.Marshal(debug)
		if err := w.q.PushDebugResult(context.WithoutCancel(ctx), publicID, b); err != nil {
			log.Error("could not return debug result", "error", err)
		}
	}
}

func (w *Worker) publishStatus(ctx context.Context, job *service.RunJob, st domain.RunStatus) {
	run := domain.Run{ID: job.PublicID, Kind: job.Kind, Status: st, TargetHost: job.Request.TargetHost}
	_ = w.q.Publish(ctx, job.PublicID, domain.RunEvent{Type: "status", Run: &run})
}

// hooksFile is a user's hooks module and where it goes in the run directory.
type hooksFile struct {
	path   string
	script string
	owner  string // the request it belongs to, for error messages (flows)
}

// hooksFiles lists the scripts of a run. main.js always imports hooks.js, so
// load tests and debug sends get one even without a script.
func hooksFiles(job *service.RunJob) []hooksFile {
	if job.Flow == nil {
		script := ""
		if s := job.Request.Request.HooksScript; s != nil {
			script = *s
		}
		return []hooksFile{{path: runplan.HooksFile, script: script}}
	}
	var out []hooksFile
	for i, st := range job.Flow.Steps {
		if s := st.Request.HooksScript; s != nil {
			out = append(out, hooksFile{path: runplan.StepHooksFile(i), script: *s, owner: st.Request.Name})
		}
	}
	return out
}

// prepareDir creates the isolated run directory with the engine, config, hooks
// and dataset.
//
// Hooks modules are written verbatim (so error line numbers match the editor).
// They are checked again here, even though the API checked them before queueing:
// the worker does not trust stored data, and an import of anything but a k6
// built-in module would make k6 fetch code through its module loader, which the
// target guard does not cover.
func (w *Worker) prepareDir(dir string, plan runplan.Plan, hooks []hooksFile, dataset []byte) error {
	for _, h := range hooks {
		if issues := scriptcheck.Check(h.script); len(issues) > 0 {
			first := issues[0]
			what := "the hooks script"
			if h.owner != "" {
				what = fmt.Sprintf("the hooks script of %q", h.owner)
			}
			return fmt.Errorf("%s was refused (line %d:%d): %s", what, first.Line, first.Column, first.Message)
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create run dir: %w", err)
	}
	err := filepath.WalkDir(w.cfg.EngineDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(w.cfg.EngineDir, path)
		if err != nil || !filepath.IsLocal(rel) && rel != "." {
			return fmt.Errorf("unexpected engine path %q", path)
		}
		if d.IsDir() {
			if name := d.Name(); rel != "." && (name == "test" || name == "node_modules" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dir, rel), 0o700)
		}
		if filepath.Ext(path) != ".js" {
			return nil
		}
		b, err := os.ReadFile(path) //nolint:gosec // engine files from configured ENGINE_DIR
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, rel), b, 0o600) //nolint:gosec // rel is local (checked above)
	})
	if err != nil {
		return fmt.Errorf("copy engine: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, runplan.ConfigFile), plan.Config, 0o600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	for _, h := range hooks {
		script := h.script
		if strings.TrimSpace(script) == "" {
			script = "// no hooks\nexport {};\n"
		}
		path := filepath.Join(dir, h.path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fmt.Errorf("create hooks dir: %w", err)
		}
		if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
			return fmt.Errorf("write hooks: %w", err)
		}
	}
	if dataset != nil {
		if err := os.WriteFile(filepath.Join(dir, runplan.DatasetFile), dataset, 0o600); err != nil {
			return fmt.Errorf("write dataset: %w", err)
		}
	}
	return nil
}

type liveAggregator struct {
	mu    sync.Mutex
	agg   *k6out.Aggregator
	codes map[string]uint64
}

func (l *liveAggregator) add(p k6out.Point) {
	l.mu.Lock()
	l.agg.Add(p)
	if p.Metric == "http_reqs" {
		if s := p.Tags["status"]; s != "" {
			l.codes[s]++
		}
	}
	l.mu.Unlock()
}

func (l *liveAggregator) flush(all bool) []domain.MetricSample {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.agg.Flush(all)
}

// buildPlan turns a claimed job into a k6 invocation.
func (w *Worker) buildPlan(job *service.RunJob) (runplan.Plan, error) {
	if job.Kind == domain.RunKindFlow {
		if job.Flow == nil {
			return runplan.Plan{}, errors.New("the flow run has no steps")
		}
		return runplan.BuildFlow(runplan.FlowInputs{
			Base: job.Request, Flow: *job.Flow, EnvSecrets: job.EnvSecrets, AuthSecrets: job.FlowAuthSecrets,
			BlockedCIDRs: w.cfg.BlockedCIDRs, LoopbackIP: w.cfg.LoopbackIP, MaxBody: w.cfg.Limits.MaxDebugBodyBytes + 4096, // masked, then cut
			MaxRunDuration: w.cfg.MaxRunDuration, UserAgent: w.cfg.UserAgent,
		})
	}
	in := runplan.Inputs{
		Mode: job.Kind, Request: job.Request, Load: job.Load, EnvSecrets: job.EnvSecrets, Auth: job.AuthSecrets,
		AuthTest: job.Request.AuthTest, AllowedHosts: job.Request.AllowedHosts, DatasetSecrets: job.DatasetSecrets,
		BlockedCIDRs: w.cfg.BlockedCIDRs, LoopbackIP: w.cfg.LoopbackIP, MaxDebugBody: w.cfg.Limits.MaxDebugBodyBytes + 4096, // masked, then cut
		MaxDebugBinary: w.cfg.Limits.MaxDebugBinaryBytes,
		DebugTimeout:   w.cfg.DebugTimeout, MaxRunDuration: w.cfg.MaxRunDuration, UserAgent: w.cfg.UserAgent,
	}
	if d := job.Request.Debug; d != nil {
		in.DryRun, in.Iterations = d.DryRun, d.Iterations
	}
	return runplan.Build(in)
}

// execute runs k6 for a claimed job and computes the outcome.
func (w *Worker) execute(ctx context.Context, job *service.RunJob) (service.RunOutcome, *domain.DebugResult) {
	fail := func(msg string) (service.RunOutcome, *domain.DebugResult) {
		return service.RunOutcome{Status: domain.RunError, Error: msg}, nil
	}
	plan, err := w.buildPlan(job)
	if err != nil {
		return fail(err.Error())
	}
	red := plan.Redactor
	dir := filepath.Join(w.cfg.WorkDir, job.PublicID)
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			w.logger.Warn("could not remove run dir", "dir", dir, "error", err)
		}
	}()
	if err := w.prepareDir(dir, plan, hooksFiles(job), job.DatasetRows); err != nil {
		return fail(err.Error())
	}

	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	var aborted, shutdown atomic.Bool
	go func() {
		select {
		case <-ctx.Done():
			shutdown.Store(true)
			cancel()
		case <-runCtx.Done():
		}
	}()
	if ch, err := w.q.Controls(runCtx, job.PublicID); err == nil {
		go func() {
			for cmd := range ch {
				if cmd == queue.ControlAbort {
					aborted.Store(true)
					cancel()
				}
			}
		}()
	}
	beat := func() {
		if abort, err := w.svc.HeartbeatRun(runCtx, job.PublicID); err == nil && abort {
			aborted.Store(true)
			cancel()
		}
	}
	beat() // an abort may have arrived before we subscribed

	live := &liveAggregator{agg: k6out.NewAggregator(), codes: map[string]uint64{}}
	record := func(samples []domain.MetricSample) {
		if len(samples) == 0 || job.Kind != domain.RunKindLoad {
			return
		}
		if err := w.svc.RecordMetrics(context.WithoutCancel(ctx), job.RunID, samples); err != nil {
			w.logger.Warn("could not store metrics", "run_id", job.PublicID, "error", err)
		}
		_ = w.q.Publish(context.WithoutCancel(ctx), job.PublicID, domain.RunEvent{Type: "metrics", Samples: samples})
	}
	bgDone := make(chan struct{})
	var bg sync.WaitGroup
	bg.Go(func() {
		flushT := time.NewTicker(time.Second)
		beatT := time.NewTicker(w.cfg.HeartbeatEvery)
		defer flushT.Stop()
		defer beatT.Stop()
		for {
			select {
			case <-bgDone:
				return
			case <-flushT.C:
				record(live.flush(false))
			case <-beatT.C:
				beat()
			}
		}
	})

	spec := runner.Spec{Dir: dir, Args: plan.Args, Env: plan.Env, Timeout: plan.Timeout}
	if job.Kind == domain.RunKindLoad {
		spec.MetricsFile, spec.OnPoint = runplan.MetricsFile, live.add
	}
	var flow *flowRecorder
	if job.Kind == domain.RunKindFlow {
		flow = newFlowRecorder(*job.Flow, red, w.cfg.Limits.MaxDebugBodyBytes, w.cfg.Limits.MaxRunLogLines,
			func(step domain.RunStep, detail *domain.StepDetail) {
				w.recordStep(context.WithoutCancel(ctx), job, step, detail)
			})
		spec.ConsoleFile, spec.OnConsole = runplan.ConsoleFile, flow.line
	}
	res, runErr := w.runner.Run(runCtx, spec)
	close(bgDone)
	bg.Wait()
	record(live.flush(true))

	out := service.RunOutcome{}
	if runErr == nil {
		code := res.ExitCode
		out.ExitCode = &code
	}

	// End-of-test summary (load runs).
	if job.Kind == domain.RunKindLoad {
		if raw, err := os.ReadFile(filepath.Join(dir, runplan.SummaryFile)); err == nil { //nolint:gosec // inside run dir
			raw = red.Bytes(raw)
			live.mu.Lock()
			sum, perr := k6out.ParseSummary(raw, live.codes, live.agg.MaxVUs())
			live.mu.Unlock()
			if perr == nil {
				out.Summary, out.RawSummary = &sum, raw
			}
		}
	}

	// Console output: script/engine logs and debug events.
	var debugEvents []k6out.DebugEvent
	var logs []k6out.ConsoleLine
	if flow != nil {
		logs = flow.logs // read while k6 ran
	} else if f, err := os.Open(filepath.Join(dir, runplan.ConsoleFile)); err == nil { //nolint:gosec // inside run dir
		logs, debugEvents, _ = k6out.ReadConsole(f, runplan.DebugPrefix)
		_ = f.Close()
	}
	out.LogLinesDropped = w.storeLogs(ctx, job, logs, red)
	if flow != nil {
		out.LogLinesDropped += flow.dropped
	}

	switch {
	case aborted.Load():
		out.Status = domain.RunAborted
	case shutdown.Load():
		out.Status, out.Error = domain.RunError, "the worker shut down during the run"
	case runErr != nil:
		out.Status, out.Error = domain.RunError, red.String(runErr.Error())
	case res.TimedOut:
		out.Status, out.Error = domain.RunError, fmt.Sprintf("the run exceeded its time limit of %s", plan.Timeout)
	case res.ExitCode == 0 && flow != nil:
		out.Status, out.Error = flow.outcome(runplan.FlowTimeLimit(*job.Flow, w.cfg.MaxRunDuration))
	case res.ExitCode == 0:
		out.Status = domain.RunPassed
	case res.ExitCode == 99:
		out.Status = domain.RunFailed
		out.Error = "thresholds crossed"
	default:
		out.Status = domain.RunError
		out.Error = red.String(fmt.Sprintf("k6 exited with code %d: %s", res.ExitCode, k6out.StderrError(res.Stderr)))
	}

	if job.Kind != domain.RunKindDebug {
		return out, nil
	}
	dbg := buildDebugResult(debugEvents, logs, red, w.cfg.Limits.MaxDebugBodyBytes, w.cfg.Limits.MaxDebugBinaryBytes)
	dbg.DurationMs = res.Duration.Milliseconds()
	if out.Status == domain.RunPassed {
		for _, c := range dbg.Checks {
			if !c.Passed {
				out.Status = domain.RunFailed
				break
			}
		}
	}
	return out, dbg
}

// storeLogs masks and stores up to MaxRunLogLines console lines; it returns
// how many were dropped.
func (w *Worker) storeLogs(ctx context.Context, job *service.RunJob, lines []k6out.ConsoleLine, red *redact.Redactor) uint32 {
	limit := w.cfg.Limits.MaxRunLogLines
	if job.Kind == domain.RunKindDebug || len(lines) == 0 {
		return 0
	}
	var first time.Time
	for _, l := range lines {
		if !l.Time.IsZero() {
			first = l.Time
			break
		}
	}
	kept := lines[:min(len(lines), limit)]
	logs := make([]domain.RunLog, len(kept))
	for i, l := range kept {
		var off uint32
		if !l.Time.IsZero() && !first.IsZero() {
			off = uint32(max(l.Time.Sub(first).Milliseconds(), 0)) //nolint:gosec // bounded by run length
		}
		level := l.Level
		if level == "warning" {
			level = "warn"
		}
		logs[i] = domain.RunLog{Seq: uint32(i + 1), TOffsetMs: off, Level: level, Source: "script", Message: red.String(l.Message)} //nolint:gosec // bounded
	}
	if err := w.svc.RecordLogs(context.WithoutCancel(ctx), job.RunID, logs); err != nil {
		w.logger.Warn("could not store logs", "run_id", job.PublicID, "error", err)
	}
	return uint32(len(lines) - len(kept)) //nolint:gosec // non-negative
}

// buildDebugResult assembles the engine's debug events, masking every
// string before it leaves the worker and truncating bodies after masking.
// Text bodies are cut at maxBody bytes; base64 (binary) bodies at maxBinary raw bytes.
func buildDebugResult(events []k6out.DebugEvent, logs []k6out.ConsoleLine, red *redact.Redactor, maxBody, maxBinary int) *domain.DebugResult {
	res := &domain.DebugResult{
		Checks: []domain.DebugCheck{}, Auth: []domain.DebugAuthStep{}, Iterations: []domain.DebugIteration{},
		Logs: []string{}, Warnings: []string{},
	}
	maskHeaders := func(h map[string][]string) map[string][]string {
		out := make(map[string][]string, len(h))
		for k, vs := range h {
			mv := make([]string, len(vs))
			for i, v := range vs {
				mv[i] = red.String(v)
			}
			out[k] = mv
		}
		return out
	}
	cut := func(body string, truncated bool) (string, bool) {
		body = red.String(body)
		if len(body) > maxBody {
			return body[:maxBody], true
		}
		return body, truncated
	}
	// A binary body is base64: it is cut at the encoded length of maxBinary raw bytes.
	cutBinary := func(body string, truncated bool) (string, bool) {
		body = red.String(body)
		if limit := base64Len(maxBinary); len(body) > limit {
			return body[:limit], true
		}
		return body, truncated
	}
	// Events carry the iteration they belong to (a dry run may have several).
	byIter := map[int]*domain.DebugIteration{}
	iter := func(n int) *domain.DebugIteration {
		it, ok := byIter[n]
		if !ok {
			it = &domain.DebugIteration{Iteration: n, Checks: []domain.DebugCheck{}, Auth: []domain.DebugAuthStep{}, Warnings: []string{}}
			byIter[n] = it
		}
		return it
	}
	for _, ev := range events {
		it := iter(ev.Iteration)
		switch ev.Type {
		case "request":
			var r domain.DebugRequest
			if json.Unmarshal(ev.Data, &r) == nil {
				r.URL = red.String(r.URL)
				r.Headers = maskHeaders(r.Headers)
				r.Body, r.BodyTruncated = cut(r.Body, r.BodyTruncated)
				it.Request = &r
			}
		case "response":
			var r domain.DebugResponse
			if json.Unmarshal(ev.Data, &r) == nil {
				r.Headers = maskHeaders(r.Headers)
				if r.BodyEncoding == "base64" {
					r.Body, r.BodyTruncated = cutBinary(r.Body, r.BodyTruncated)
				} else {
					r.Body, r.BodyTruncated = cut(r.Body, r.BodyTruncated)
				}
				r.Error = red.String(r.Error)
				it.Response = &r
			}
		case "checks":
			var c []domain.DebugCheck
			if json.Unmarshal(ev.Data, &c) == nil {
				it.Checks = c
			}
		case "auth":
			var st domain.DebugAuthStep
			if json.Unmarshal(ev.Data, &st) == nil {
				st.URL = red.String(st.URL)
				st.Message = red.String(st.Message)
				it.Auth = append(it.Auth, st)
			}
		case "warning":
			var msg string
			if json.Unmarshal(ev.Data, &msg) == nil {
				it.Warnings = append(it.Warnings, red.String(msg))
			}
		case "error":
			var msg string
			if json.Unmarshal(ev.Data, &msg) == nil {
				it.Error = red.String(msg)
			}
		}
	}
	for _, n := range slices.Sorted(maps.Keys(byIter)) {
		res.Iterations = append(res.Iterations, *byIter[n])
	}
	// The fields of the result itself describe the last iteration.
	if n := len(res.Iterations); n > 0 {
		last := res.Iterations[n-1]
		res.Request, res.Response, res.Checks, res.Auth, res.Warnings, res.Error = last.Request, last.Response, last.Checks, last.Auth, last.Warnings, last.Error
	}
	for _, l := range logs {
		if len(res.Logs) >= 200 {
			break
		}
		res.Logs = append(res.Logs, red.String(l.Message))
	}
	return res
}

// base64Len is the length of the standard base64 encoding of n bytes.
func base64Len(n int) int { return 4 * ((n + 2) / 3) }
