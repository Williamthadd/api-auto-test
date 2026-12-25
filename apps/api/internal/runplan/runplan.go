// Package runplan turns a run's snapshots into everything k6 needs: the
// engine's config.json (no secrets), the k6 command line and the process
// environment (secrets only as AAT_SECRET_* variables).
//
// It is pure (no I/O) so the security-relevant choices are unit-tested:
// security flags go on the command line, where they override anything a
// script could set in its options; the environment is built from scratch so
// no worker variable (database DSN, encryption key) leaks into k6's __ENV.
package runplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/redact"
)

// Files the worker writes into every run directory.
const (
	ConfigFile  = "config.json"
	HooksFile   = "hooks.js"
	MetricsFile = "metrics.json"
	ConsoleFile = "console.log"
	SummaryFile = "summary.json"
	EntryFile   = "main.js"
	FlowFile    = "flow.js" // entry point of automation flows
	DatasetFile = "dataset.json"
)

// StepHooksFile is where the script of step i of a flow goes.
func StepHooksFile(i int) string { return fmt.Sprintf("step-%d/%s", i, HooksFile) }

// DebugPrefix marks structured lines emitted by the engine in debug mode.
const DebugPrefix = "__AAT_DEBUG__ "

// SystemTags limits metric tags to bounded-cardinality ones (no raw URLs).
var SystemTags = []string{"status", "method", "name", "scenario", "check", "error_code", "expected_response", "proto", "group"}

// TrendStats are the summary statistics requested from k6.
var TrendStats = []string{"avg", "min", "med", "max", "p(90)", "p(95)", "p(99)"}

// Inputs are everything Build needs. Secret values are only placed in Env.
type Inputs struct {
	Mode     domain.RunKind
	Request  domain.RunRequestSnapshot
	Load     domain.RunLoadSnapshot // ignored in debug mode
	AuthTest bool                   // debug only: just acquire the profile's credential
	// DryRun (debug only) resolves the request and runs the hooks without sending it.
	DryRun bool
	// Iterations (debug only) is how many iterations to run (default 1).
	Iterations int
	// AllowedHosts, when non-nil, are the only hosts the final request URL may
	// have (set when a workspace allowlist is required, so a hook cannot move
	// the load to a host that was never verified).
	AllowedHosts []string
	// DatasetSecrets are the values of the dataset's credential-like columns,
	// masked in all output like secrets.
	DatasetSecrets []string
	EnvSecrets     map[string]string // environment secret variables by key
	Auth           map[string]string // auth profile secrets by key
	// BlockedCIDRs come from the target guard; empty when private targets are allowed.
	BlockedCIDRs []string
	// LoopbackIP, when set, is where k6 connects for "localhost" and
	// "127.0.0.1". The URL and Host header stay as written.
	LoopbackIP   string
	MaxDebugBody int
	// MaxDebugBinary is the raw size up to which a binary debug response is returned whole.
	MaxDebugBinary int
	DebugTimeout   time.Duration
	MaxRunDuration time.Duration
	UserAgent      string
}

// Plan is a ready-to-run k6 invocation.
type Plan struct {
	Config  []byte   // config.json content
	Args    []string // after the k6 binary
	Env     []string // complete process environment (KEY=value)
	Timeout time.Duration
	// Redactor masks every secret value in captured output.
	Redactor *redact.Redactor
}

// EngineAuth is the auth section of config.json.
type EngineAuth struct {
	Type      domain.AuthType   `json:"type"`
	Config    json.RawMessage   `json:"config"`
	SecretEnv map[string]string `json:"secretEnv"` // secret key → env var name
}

// EngineConfig is config.json, read by k6/engine/main.js.
type EngineConfig struct {
	Version    int                `json:"version"`
	Mode       domain.RunKind     `json:"mode"`
	AuthTest   bool               `json:"authTest,omitempty"`
	Request    domain.RequestSpec `json:"request"`
	Auth       *EngineAuth        `json:"auth"`
	Vars       map[string]string  `json:"vars"`
	SecretVars map[string]string  `json:"secretVars"` // variable name → env var name
	ThinkTime  domain.ThinkTime   `json:"thinkTime"`
	Debug      EngineDebug        `json:"debug"`
	NeedsBody  bool               `json:"needsBody"`
	Options    map[string]any     `json:"options"`
	Dataset    *EngineDataset     `json:"dataset,omitempty"`
	// LiteralBody sends the request's body as it is, without resolving templates in it.
	LiteralBody bool `json:"literalBody,omitempty"`
	// AllowedHosts is null when requests may go to any host that passes the guard.
	AllowedHosts []string `json:"allowedHosts"`
}

// EngineDataset tells the engine how to pick rows from dataset.json.
type EngineDataset struct {
	Strategy    string   `json:"strategy"`
	OnExhausted string   `json:"onExhausted"`
	Columns     []string `json:"columns"`
	Rows        uint32   `json:"rows"`
}

// EngineDebug configures debug-mode capture.
type EngineDebug struct {
	MaxBodyBytes int `json:"maxBodyBytes"`
	// MaxBinaryBytes is the raw size up to which a binary response body is returned.
	MaxBinaryBytes int `json:"maxBinaryBytes"`
	// Send is false for a dry run: the request is resolved and shown, not sent.
	Send bool `json:"send"`
}

// engineAuthTypes are the auth types the engine can apply: static credentials
// (none, bearer, basic, api key, digest) and credentials acquired at run time
// (OAuth2 grants, login flows, cookie sessions).
var engineAuthTypes = []domain.AuthType{
	domain.AuthTypeNone, domain.AuthTypeBearer, domain.AuthTypeBasic, domain.AuthTypeDigest, domain.AuthTypeAPIKey,
	domain.AuthTypeOAuth2ClientCredentials, domain.AuthTypeOAuth2Password, domain.AuthTypeLoginFlow, domain.AuthTypeCookieSession,
}

// SupportsAuth reports whether the engine can apply auth type t.
func SupportsAuth(t domain.AuthType) bool { return slices.Contains(engineAuthTypes, t) }

func seconds(n int) string { return strconv.Itoa(n) + "s" }

// secretEnv collects the k6 process environment and everything the redactor
// has to mask. Secret values go nowhere else.
type secretEnv struct {
	env    []string
	values []string
	basics []redact.Basic
}

func newSecretEnv() *secretEnv { return &secretEnv{env: []string{"K6_NO_USAGE_REPORT=true"}} }

func (s *secretEnv) add(name, value string) {
	s.env = append(s.env, name+"="+value)
	s.values = append(s.values, value)
}

// variables returns the environment's plain variables, and the names of the
// process variables holding its secret ones.
func (s *secretEnv) variables(e *domain.EnvironmentSnapshot, secrets map[string]string) (vars, secretVars map[string]string) {
	vars, secretVars = map[string]string{}, map[string]string{}
	if e == nil {
		return vars, secretVars
	}
	maps.Copy(vars, e.Vars)
	for i, k := range slices.Sorted(maps.Keys(secrets)) {
		name := fmt.Sprintf("AAT_SECRET_V%d", i)
		secretVars[k] = name
		s.add(name, secrets[k])
	}
	return vars, secretVars
}

// auth converts an auth profile for the engine; its secrets become <prefix><n>.
func (s *secretEnv) auth(a *domain.AuthSnapshot, secrets map[string]string, prefix string) (*EngineAuth, error) {
	if a == nil || a.Type == domain.AuthTypeNone {
		return nil, nil
	}
	if !SupportsAuth(a.Type) {
		return nil, fmt.Errorf("auth type %s is not supported by the engine yet", a.Type)
	}
	ea := &EngineAuth{Type: a.Type, Config: a.Config, SecretEnv: map[string]string{}}
	for i, k := range slices.Sorted(maps.Keys(secrets)) {
		name := fmt.Sprintf("%s%d", prefix, i)
		ea.SecretEnv[k] = name
		s.add(name, secrets[k])
	}
	switch a.Type {
	case domain.AuthTypeBasic, domain.AuthTypeDigest:
		// Basic sends base64(user:pass); digest credentials travel in the URL.
		var c domain.UsernameConfig
		if err := json.Unmarshal(a.Config, &c); err == nil {
			s.basics = append(s.basics, redact.Basic{Username: c.Username, Password: secrets["password"]})
		}
	case domain.AuthTypeOAuth2ClientCredentials, domain.AuthTypeOAuth2Password:
		// Client authentication "basic" sends base64(clientId:clientSecret).
		var c domain.OAuth2Config
		if err := json.Unmarshal(a.Config, &c); err == nil {
			s.basics = append(s.basics, redact.Basic{Username: c.ClientID, Password: secrets["clientSecret"]})
		}
	}
	return ea, nil
}

// withDefaultChecks adds the default checks of GraphQL requests: a 2xx status
// and no top-level errors field. (The engine itself defaults REST to 2xx.)
func withDefaultChecks(req domain.RequestSpec) domain.RequestSpec {
	if req.Protocol == domain.ProtocolGraphQL && len(req.Checks) == 0 {
		req.Checks = []domain.Check{
			{Type: domain.CheckStatusRange, Name: "status is 2xx", Min: 200, Max: 299},
			{Type: domain.CheckGraphQLNoErrors},
		}
	}
	return req
}

// k6Options are the options every run has.
func k6Options(insecureSkipTLS bool, loopbackIP string) map[string]any {
	o := map[string]any{
		"summaryTrendStats":     TrendStats,
		"insecureSkipTLSVerify": insecureSkipTLS,
		"setupTimeout":          "60s",
		"teardownTimeout":       "60s",
	}
	if loopbackIP != "" {
		o["hosts"] = map[string]string{"localhost": loopbackIP, "127.0.0.1": loopbackIP}
	}
	return o
}

// k6Args is the k6 command line for entry. Security settings belong here: the
// command line overrides whatever a script could put in its options.
func k6Args(entry, userAgent string, blockedCIDRs []string, metrics bool) []string {
	args := []string{
		"run", "--quiet", "--no-color", "--no-usage-report",
		"--address", "", // no REST API server (and no port clashes between runs)
		"--log-format", "json",
		"--console-output", ConsoleFile,
		"--system-tags", strings.Join(SystemTags, ","),
		"--include-system-env-vars=true", // the environment is built from scratch
	}
	if userAgent != "" {
		args = append(args, "--user-agent", userAgent)
	}
	if metrics {
		args = append(args, "--out", "json="+MetricsFile)
	}
	for _, c := range blockedCIDRs {
		args = append(args, "--blacklist-ip", c)
	}
	return append(args, entry)
}

// Build assembles the plan of a load test or debug send.
func Build(in Inputs) (Plan, error) {
	req := withDefaultChecks(in.Request.Request)
	switch req.Protocol {
	case domain.ProtocolREST, domain.ProtocolGraphQL, domain.ProtocolWebSocket:
	default:
		return Plan{}, fmt.Errorf("protocol %s is not supported by the engine yet", req.Protocol)
	}
	secrets := newSecretEnv()
	maxBinary := in.MaxDebugBinary
	if maxBinary <= 0 {
		maxBinary = domain.DefaultMaxDebugBinaryBytes
	}

	// The hooks script is written to hooks.js verbatim (so line numbers match the
	// editor); it does not belong in config.json as well.
	req.HooksScript = nil
	cfg := EngineConfig{
		Version: 1, Mode: in.Mode, AuthTest: in.AuthTest && in.Mode == domain.RunKindDebug, Request: req,
		Debug: EngineDebug{MaxBodyBytes: in.MaxDebugBody, MaxBinaryBytes: maxBinary, Send: !in.DryRun}, AllowedHosts: in.AllowedHosts,
		LiteralBody: in.Request.LiteralBody,
	}
	if ds := in.Request.Dataset; ds != nil {
		cfg.Dataset = &EngineDataset{Strategy: ds.Strategy, OnExhausted: ds.OnExhausted, Columns: ds.Columns, Rows: ds.Rows}
		secrets.values = append(secrets.values, in.DatasetSecrets...)
	}
	cfg.Vars, cfg.SecretVars = secrets.variables(in.Request.Environment, in.EnvSecrets)
	auth, err := secrets.auth(in.Request.Auth, in.Auth, "AAT_SECRET_A")
	if err != nil {
		return Plan{}, err
	}
	cfg.Auth = auth
	cfg.NeedsBody = in.Mode == domain.RunKindDebug || needsBody(req.Checks)

	options := k6Options(req.InsecureSkipTLS, in.LoopbackIP)
	if auth != nil && auth.Type == domain.AuthTypeCookieSession {
		// k6 clears a VU's cookie jar every iteration by default, which would drop the session.
		options["noCookiesReset"] = true
	}
	var timeout time.Duration
	switch in.Mode {
	case domain.RunKindDebug:
		options["scenarios"] = map[string]any{"main": map[string]any{
			"executor": domain.ExecPerVUIterations, "vus": 1, "iterations": max(1, in.Iterations),
			"maxDuration": seconds(int(in.DebugTimeout.Seconds())),
		}}
		timeout = in.DebugTimeout + 10*time.Second
	case domain.RunKindLoad:
		sc, err := Scenario(in.Load.Spec)
		if err != nil {
			return Plan{}, err
		}
		options["scenarios"] = map[string]any{"main": sc}
		options["thresholds"] = Thresholds(in.Load.Thresholds)
		cfg.ThinkTime = in.Load.Spec.ThinkTime
		grace := in.Load.Spec.GracefulStopSec
		if grace == 0 {
			grace = 30 // k6 default
		}
		timeout = time.Duration(in.Load.Spec.TotalDurationSec()+grace)*time.Second + 3*time.Minute // + setup/teardown/startup
		if in.MaxRunDuration > 0 && timeout > in.MaxRunDuration {
			timeout = in.MaxRunDuration
		}
	default:
		return Plan{}, errors.New("unknown run mode")
	}
	cfg.Options = options

	cfgJSON, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return Plan{}, fmt.Errorf("encode engine config: %w", err)
	}

	return Plan{
		Config: cfgJSON, Args: k6Args(EntryFile, in.UserAgent, in.BlockedCIDRs, in.Mode == domain.RunKindLoad), Env: secrets.env, Timeout: timeout,
		Redactor: redact.New(secrets.values, secrets.basics...),
	}, nil
}

func needsBody(checks []domain.Check) bool {
	for _, c := range checks {
		switch c.Type {
		case domain.CheckBodyContains, domain.CheckJSONPathEquals, domain.CheckGraphQLNoErrors:
			return true
		}
	}
	return false
}

func stages(st []domain.Stage) []map[string]any {
	out := make([]map[string]any, len(st))
	for i, s := range st {
		out[i] = map[string]any{"duration": seconds(s.DurationSec), "target": s.Target}
	}
	return out
}

// Scenario converts a validated LoadSpec into a k6 scenario.
func Scenario(s domain.LoadSpec) (map[string]any, error) {
	sc := map[string]any{"executor": s.Executor}
	switch s.Executor {
	case domain.ExecConstantVUs:
		sc["vus"], sc["duration"] = s.VUs, seconds(s.DurationSec)
	case domain.ExecRampingVUs:
		sc["startVUs"], sc["stages"] = s.StartVUs, stages(s.Stages)
	case domain.ExecConstantArrivalRate:
		sc["rate"], sc["timeUnit"], sc["duration"] = s.Rate, seconds(s.TimeUnitSec), seconds(s.DurationSec)
		sc["preAllocatedVUs"], sc["maxVUs"] = s.PreAllocatedVUs, s.MaxVUs
	case domain.ExecRampingArrivalRate:
		sc["startRate"], sc["timeUnit"], sc["stages"] = s.StartRate, seconds(s.TimeUnitSec), stages(s.Stages)
		sc["preAllocatedVUs"], sc["maxVUs"] = s.PreAllocatedVUs, s.MaxVUs
	case domain.ExecPerVUIterations, domain.ExecSharedIterations:
		sc["vus"], sc["iterations"], sc["maxDuration"] = s.VUs, s.Iterations, seconds(s.MaxDurationSec)
	default:
		return nil, fmt.Errorf("unknown executor %q", s.Executor)
	}
	if s.GracefulStopSec > 0 {
		sc["gracefulStop"] = seconds(s.GracefulStopSec)
	}
	return sc, nil
}

// Thresholds converts validated thresholds into k6's options format.
func Thresholds(ts []domain.Threshold) map[string][]map[string]any {
	out := map[string][]map[string]any{}
	for _, t := range ts {
		entry := map[string]any{"threshold": t.Expression()}
		if t.AbortOnFail {
			entry["abortOnFail"] = true
			entry["delayAbortEval"] = "5s" // avoid aborting on the first sparse seconds
		}
		out[t.Metric] = append(out[t.Metric], entry)
	}
	return out
}
