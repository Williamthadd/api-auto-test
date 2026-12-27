package domain

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// RunKind distinguishes load tests, single debug sends and automation flows.
type RunKind string

// Run kinds.
const (
	RunKindLoad  RunKind = "load"
	RunKindDebug RunKind = "debug"
	RunKindFlow  RunKind = "flow"
)

// RunStatus is a run's lifecycle state.
type RunStatus string

// Run statuses. passed/failed/aborted/error are terminal.
const (
	RunQueued  RunStatus = "queued"
	RunRunning RunStatus = "running"
	RunPassed  RunStatus = "passed"  // k6 exit 0 (flows: every step passed)
	RunFailed  RunStatus = "failed"  // thresholds crossed (k6 exit 99), or a flow step failed
	RunAborted RunStatus = "aborted" // stopped by a user
	RunError   RunStatus = "error"   // anything else
)

// Terminal reports whether s is final.
func (s RunStatus) Terminal() bool {
	return s == RunPassed || s == RunFailed || s == RunAborted || s == RunError
}

// AuthSnapshot is the effective auth of a run (after inheritance): type,
// non-secret config and the names of its secrets. Values are never stored.
type AuthSnapshot struct {
	ProfileID  uint64          `json:"profileId"`
	Name       string          `json:"name"`
	Type       AuthType        `json:"type"`
	Config     json.RawMessage `json:"config"`
	SecretKeys []string        `json:"secretKeys"`
}

// EnvironmentSnapshot holds an environment's non-secret values and the names
// of its secret variables.
type EnvironmentSnapshot struct {
	ID         uint64            `json:"id"`
	Name       string            `json:"name"`
	Vars       map[string]string `json:"vars"`
	SecretKeys []string          `json:"secretKeys"`
}

// RunRequestSnapshot is stored in runs.request_snapshot. It keeps the
// templated definition so history stays reproducible after edits.
type RunRequestSnapshot struct {
	RequestID   *uint64              `json:"requestId"`
	Request     RequestSpec          `json:"request"`
	Auth        *AuthSnapshot        `json:"auth"`
	Environment *EnvironmentSnapshot `json:"environment"`
	TargetHost  string               `json:"targetHost"`
	// AllowedHosts, when set, are the only hosts the final request URL may have:
	// the workspace's verified allowlist at the time the run was created.
	AllowedHosts []string `json:"allowedHosts,omitempty"`
	// Debug carries the options of a dry run or multi-iteration debug run.
	Debug *DebugOptions `json:"debug,omitempty"`
	// Dataset is the data file attached to the run (metadata only; the content is
	// decrypted by the worker into the run directory and removed afterwards).
	Dataset *DatasetSnapshot `json:"dataset,omitempty"`
	// AuthTest marks a "Test auth" run: the engine only acquires the profile's
	// credential and reports the exchange; Request is a placeholder.
	AuthTest bool `json:"authTest,omitempty"`
	// LiteralBody marks a body made from a file: templates in it are not resolved.
	LiteralBody bool `json:"literalBody,omitempty"`
}

// DebugOptions configure a debug run.
type DebugOptions struct {
	DryRun     bool `json:"dryRun"`
	Iterations int  `json:"iterations"`
}

// DatasetSnapshot records which dataset a run used and how rows are chosen.
type DatasetSnapshot struct {
	ID          uint64   `json:"id"`
	Name        string   `json:"name"`
	Strategy    string   `json:"strategy"`    // sequential | random | per-vu | unique-once
	OnExhausted string   `json:"onExhausted"` // stop | wrap (unique-once only)
	Columns     []string `json:"columns"`
	Rows        uint32   `json:"rows"`
}

// DatasetUse is the dataset attachment of a run, send or dry run.
type DatasetUse struct {
	DatasetID   *uint64 `json:"datasetId"`
	Strategy    string  `json:"datasetStrategy"`
	OnExhausted string  `json:"datasetOnExhausted"`
}

// RunLoadSnapshot is stored in runs.load_snapshot.
type RunLoadSnapshot struct {
	LoadProfileID *uint64     `json:"loadProfileId"`
	Name          string      `json:"name,omitempty"`
	Kind          LoadKind    `json:"kind"`
	Spec          LoadSpec    `json:"spec"`
	Thresholds    []Threshold `json:"thresholds"`
}

// DurationStats summarizes http_req_duration in milliseconds.
type DurationStats struct {
	Avg float64 `json:"avg"`
	P50 float64 `json:"p50"`
	P90 float64 `json:"p90"`
	P95 float64 `json:"p95"`
	P99 float64 `json:"p99"`
	Max float64 `json:"max"`
}

// ThresholdResult is the outcome of one threshold.
type ThresholdResult struct {
	Metric     string `json:"metric"`
	Expression string `json:"expression"`
	OK         bool   `json:"ok"`
}

// CheckResult counts the outcomes of one named check.
type CheckResult struct {
	Name   string `json:"name"`
	Passes uint64 `json:"passes"`
	Fails  uint64 `json:"fails"`
}

// RunSummary is the end-of-test summary.
type RunSummary struct {
	TotalRequests  uint64        `json:"totalRequests"`
	FailedRequests uint64        `json:"failedRequests"`
	ErrorRate      float64       `json:"errorRate"`
	AvgRPS         float64       `json:"avgRps"`
	MaxVUs         uint32        `json:"maxVus"`
	Duration       DurationStats `json:"durationMs"`
	DataSent       uint64        `json:"dataSentBytes"`
	// ScriptErrors counts errors thrown by the user's hooks (the script_errors metric).
	ScriptErrors uint64            `json:"scriptErrors"`
	DataReceived uint64            `json:"dataReceivedBytes"`
	Thresholds   []ThresholdResult `json:"thresholds"`
	Checks       []CheckResult     `json:"checks"`
	StatusCodes  map[string]uint64 `json:"statusCodes"`
}

// MetricSample aggregates one second of a run.
type MetricSample struct {
	T            uint32            `json:"t"` // seconds since the first sample
	VUs          uint32            `json:"vus"`
	Requests     uint32            `json:"requests"`
	Failed       uint32            `json:"failed"`
	RPS          float64           `json:"rps"`
	AvgMs        float64           `json:"avgMs"`
	P95Ms        float64           `json:"p95Ms"`
	ErrorRate    float64           `json:"errorRate"`
	ChecksPassed uint32            `json:"checksPassed"`
	ChecksFailed uint32            `json:"checksFailed"`
	DataSent     uint64            `json:"dataSent"`
	DataReceived uint64            `json:"dataReceived"`
	StatusCodes  map[string]uint32 `json:"statusCodes,omitempty"`
}

// RunLog is a captured script/engine log line (secrets masked).
type RunLog struct {
	Seq       uint32 `json:"seq"`
	TOffsetMs uint32 `json:"tOffsetMs"`
	Level     string `json:"level"`
	Source    string `json:"source"`
	Message   string `json:"message"`
}

// Run is a load test, a debug send or a run of an automation flow.
type Run struct {
	ID              string              `json:"id"` // public ULID
	Kind            RunKind             `json:"kind"`
	Status          RunStatus           `json:"status"`
	RequestID       *uint64             `json:"requestId"`
	FlowID          *uint64             `json:"flowId"` // flow runs only; null once the flow is deleted
	EnvironmentID   *uint64             `json:"environmentId"`
	LoadProfileID   *uint64             `json:"loadProfileId"`
	TargetHost      string              `json:"targetHost"`
	ExitCode        *int                `json:"exitCode"`
	Error           string              `json:"error,omitempty"`
	CreatedBy       uint64              `json:"createdBy"`
	QueuedAt        time.Time           `json:"queuedAt"`
	StartedAt       *time.Time          `json:"startedAt"`
	FinishedAt      *time.Time          `json:"finishedAt"`
	AbortRequested  bool                `json:"abortRequested"`
	LogLinesDropped uint32              `json:"logLinesDropped"`
	RequestName     string              `json:"requestName"` // flow runs: the flow's name
	Request         *RunRequestSnapshot `json:"request,omitempty"`
	Load            *RunLoadSnapshot    `json:"load,omitempty"`
	Summary         *RunSummary         `json:"summary,omitempty"`
	Steps           *FlowRunCounts      `json:"steps,omitempty"` // flow runs only
}

// StartRunInput starts a load test. Exactly one of LoadProfileID and Load is set.
type StartRunInput struct {
	RequestID     uint64           `json:"requestId"`
	EnvironmentID *uint64          `json:"environmentId"`
	LoadProfileID *uint64          `json:"loadProfileId"`
	Load          *LoadProfileSpec `json:"load"`
	DatasetUse
}

// SendInput performs a debug send. Request, when set, overrides the saved
// definition (unsaved editor changes); auth inheritance still uses the saved
// request's collection.
type SendInput struct {
	EnvironmentID *uint64      `json:"environmentId"`
	Request       *RequestSpec `json:"request"`
	// LiteralBody sends the body exactly as given: {{templates}} in it are data, not variables.
	LiteralBody bool `json:"literalBody"`
	DatasetUse
}

// DebugRequest is the request as actually sent (secrets masked).
type DebugRequest struct {
	Method        string              `json:"method"`
	URL           string              `json:"url"`
	Headers       map[string][]string `json:"headers"`
	Body          string              `json:"body"`
	BodyTruncated bool                `json:"bodyTruncated"`
}

// DebugResponse is the received response (body truncated, secrets masked).
type DebugResponse struct {
	// BodyEncoding is "text", or "base64" for binary bodies such as images and documents.
	BodyEncoding string `json:"bodyEncoding,omitempty"`
	// BodyMime is the type the body's bytes announce (its declared Content-Type, or
	// sniffed when that is missing or generic), for binary bodies.
	BodyMime      string              `json:"bodyMime,omitempty"`
	Status        int                 `json:"status"`
	Proto         string              `json:"proto"`
	Headers       map[string][]string `json:"headers"`
	Body          string              `json:"body"`
	BodyBytes     int                 `json:"bodyBytes"`
	BodyTruncated bool                `json:"bodyTruncated"`
	Timings       map[string]float64  `json:"timings"`
	Error         string              `json:"error,omitempty"`
	ErrorCode     int                 `json:"errorCode,omitempty"`
}

// DebugCheck is the outcome of one check during a debug send.
type DebugCheck struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
}

// DebugAuthStep is one credential acquisition during a debug run: an OAuth2
// token request, a login, or the retry after a 401. It never carries the credential.
type DebugAuthStep struct {
	Step         string  `json:"step"`
	Method       string  `json:"method,omitempty"`
	URL          string  `json:"url,omitempty"`
	Status       int     `json:"status,omitempty"`
	DurationMs   float64 `json:"durationMs,omitempty"`
	OK           bool    `json:"ok"`
	Message      string  `json:"message,omitempty"`
	ExpiresInSec int     `json:"expiresInSec,omitempty"`
	TTLSeconds   int     `json:"ttlSeconds,omitempty"`
}

// DebugIteration is what one iteration of a debug run did.
type DebugIteration struct {
	Iteration int             `json:"iteration"`
	Request   *DebugRequest   `json:"request"`
	Response  *DebugResponse  `json:"response"`
	Checks    []DebugCheck    `json:"checks"`
	Auth      []DebugAuthStep `json:"auth"`
	Warnings  []string        `json:"warnings"`
	Error     string          `json:"error,omitempty"`
}

// DryRunInput resolves a request through the engine, with the user's hooks,
// for a few iterations. With Send false nothing is sent to the target.
type DryRunInput struct {
	EnvironmentID *uint64      `json:"environmentId"`
	Request       *RequestSpec `json:"request"` // unsaved editor state, including its script
	Iterations    int          `json:"iterations"`
	Send          bool         `json:"send"`
	DatasetUse
}

// MaxDryRunIterations bounds a dry run.
const MaxDryRunIterations = 10

// DebugResult is returned by a debug send.
type DebugResult struct {
	RunID      string          `json:"runId"`
	Status     RunStatus       `json:"status"`
	DurationMs int64           `json:"durationMs"`
	Request    *DebugRequest   `json:"request"`
	Response   *DebugResponse  `json:"response"`
	Checks     []DebugCheck    `json:"checks"`
	Auth       []DebugAuthStep `json:"auth"`
	// Iterations has one entry per iteration of a multi-iteration run or dry
	// run; the fields above describe the last one.
	Iterations []DebugIteration `json:"iterations"`
	Logs       []string         `json:"logs"`
	Warnings   []string         `json:"warnings"`
	Error      string           `json:"error,omitempty"`
}

// RunEvent is published on a run's live stream.
type RunEvent struct {
	Type    string         `json:"type"` // status | metrics | log | steps
	Run     *Run           `json:"run,omitempty"`
	Samples []MetricSample `json:"samples,omitempty"`
	Steps   []RunStep      `json:"steps,omitempty"` // flow runs: the steps that changed
	Logs    []RunLog       `json:"logs,omitempty"`
}

// PolicyError is a refusal by a safety policy (HTTP 403 with Code).
type PolicyError struct {
	Code    string // quota_exceeded | target_blocked | target_not_allowlisted
	Message string
}

func (e *PolicyError) Error() string { return e.Message }

// Is makes errors.Is(err, ErrForbidden) true.
func (e *PolicyError) Is(target error) bool { return target == ErrForbidden }

// QuotaExceeded names the workspace limit that a run would exceed.
func QuotaExceeded(limit string, allowed, requested int64) error {
	return &PolicyError{Code: "quota_exceeded",
		Message: fmt.Sprintf("workspace quota %s exceeded: allowed %d, requested %d", limit, allowed, requested)}
}

// UnavailableError reports a temporary refusal (HTTP 502/503/504 with Code).
type UnavailableError struct {
	Code    string // runs_disabled | debug_timeout | ai_… (a problem of an AI provider)
	Message string
}

func (e *UnavailableError) Error() string { return e.Message }

var simpleVarRe = regexp.MustCompile(`\{\{\s*([A-Za-z_][A-Za-z0-9_-]*)\s*\}\}`)

// TargetHostFor resolves plain {{var}} templates in rawURL with vars and
// returns the host the run will hit. The host must not depend on dynamic
// values ({{$...}}, unknown or secret variables), because the target guard
// and the allowlist need to know it before the run starts.
func TargetHostFor(rawURL string, vars map[string]string) (resolved, host string, err error) {
	resolved = simpleVarRe.ReplaceAllStringFunc(rawURL, func(m string) string {
		name := simpleVarRe.FindStringSubmatch(m)[1]
		if v, ok := vars[name]; ok {
			return v
		}
		return m
	})
	schemeHost := resolved
	if i := strings.Index(resolved, "://"); i >= 0 {
		rest := resolved[i+3:]
		if j := strings.IndexAny(rest, "/?#"); j >= 0 {
			rest = rest[:j]
		}
		schemeHost = resolved[:i+3] + rest
	}
	if strings.Contains(schemeHost, "{{") {
		return "", "", Invalid("url", "the scheme and host must be static or come from non-secret environment variables")
	}
	u, perr := url.Parse(resolved)
	if perr != nil || u.Hostname() == "" {
		return "", "", Invalid("url", "does not resolve to an absolute URL (got %q)", schemeHost)
	}
	return resolved, strings.ToLower(strings.TrimSuffix(u.Hostname(), ".")), nil
}
