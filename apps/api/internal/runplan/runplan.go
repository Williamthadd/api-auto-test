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
	"slices"
	"strconv"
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
	DatasetFile = "dataset.json"
)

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

// Build assembles the plan.
func Build(in Inputs) (Plan, error) {
	req := in.Request.Request
	switch req.Protocol {
	case domain.ProtocolREST:
	case domain.ProtocolGraphQL:
		// The default check for GraphQL: a 2xx status and no top-level errors field.
		if len(req.Checks) == 0 {
			req.Checks = []domain.Check{
				{Type: domain.CheckStatusRange, Name: "status is 2xx", Min: 200, Max: 299},
				{Type: domain.CheckGraphQLNoErrors},
			}
		}
	case domain.ProtocolWebSocket:
	default:
		return Plan{}, fmt.Errorf("protocol %s is not supported by the engine yet", req.Protocol)
	}
	env := []string{"K6_NO_USAGE_REPORT=true"}
	var secretValues []string
	var basics []redact.Basic
	maxBinary := in.MaxDebugBinary
	if maxBinary <= 0 {
		maxBinary = domain.DefaultMaxDebugBinaryBytes
	}

	// The hooks script is written to hooks.js verbatim (so line numbers match the
	// editor); it does not belong in config.json as well.
	req.HooksScript = nil
	cfg := EngineConfig{
		Version: 1, Mode: in.Mode, AuthTest: in.AuthTest && in.Mode == domain.RunKindDebug, Request: req, Vars: map[string]string{}, SecretVars: map[string]string{},
		Debug: EngineDebug{MaxBodyBytes: in.MaxDebugBody, MaxBinaryBytes: maxBinary, Send: !in.DryRun}, AllowedHosts: in.AllowedHosts,
	}
	if ds := in.Request.Dataset; ds != nil {
		cfg.Dataset = &EngineDataset{Strategy: ds.Strategy, OnExhausted: ds.OnExhausted, Columns: ds.Columns, Rows: ds.Rows}
		secretValues = append(secretValues, in.DatasetSecrets...)
	}
	if e := in.Request.Environment; e != nil {
		for k, v := range e.Vars {
			cfg.Vars[k] = v
		}
		keys := slices.Sorted(mapKeys(in.EnvSecrets))
		for i, k := range keys {
			name := fmt.Sprintf("AAT_SECRET_V%d", i)
			cfg.SecretVars[k] = name
			env = append(env, name+"="+in.EnvSecrets[k])
			secretValues = append(secretValues, in.EnvSecrets[k])
		}
	}
	keepCookies := false // cookie sessions must survive from one iteration to the next
	if a := in.Request.Auth; a != nil && a.Type != domain.AuthTypeNone {
		if !SupportsAuth(a.Type) {
			return Plan{}, fmt.Errorf("auth type %s is not supported by the engine yet", a.Type)
		}
		ea := &EngineAuth{Type: a.Type, Config: a.Config, SecretEnv: map[string]string{}}
		keys := slices.Sorted(mapKeys(in.Auth))
		for i, k := range keys {
			name := fmt.Sprintf("AAT_SECRET_A%d", i)
			ea.SecretEnv[k] = name
			env = append(env, name+"="+in.Auth[k])
			secretValues = append(secretValues, in.Auth[k])
		}
		switch a.Type {
		case domain.AuthTypeBasic, domain.AuthTypeDigest:
			// Basic sends base64(user:pass); digest credentials travel in the URL.
			var c domain.UsernameConfig
			if err := json.Unmarshal(a.Config, &c); err == nil {
				basics = append(basics, redact.Basic{Username: c.Username, Password: in.Auth["password"]})
			}
		case domain.AuthTypeCookieSession:
			keepCookies = true
		case domain.AuthTypeOAuth2ClientCredentials, domain.AuthTypeOAuth2Password:
			// Client authentication "basic" sends base64(clientId:clientSecret).
			var c domain.OAuth2Config
			if err := json.Unmarshal(a.Config, &c); err == nil {
				basics = append(basics, redact.Basic{Username: c.ClientID, Password: in.Auth["clientSecret"]})
			}
		}
		cfg.Auth = ea
	}
	cfg.NeedsBody = in.Mode == domain.RunKindDebug || needsBody(req.Checks)

	options := map[string]any{
		"summaryTrendStats":     TrendStats,
		"insecureSkipTLSVerify": req.InsecureSkipTLS,
		"setupTimeout":          "60s",
		"teardownTimeout":       "60s",
	}
	if in.LoopbackIP != "" {
		options["hosts"] = map[string]string{"localhost": in.LoopbackIP, "127.0.0.1": in.LoopbackIP}
	}
	if keepCookies {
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

	args := []string{
		"run", "--quiet", "--no-color", "--no-usage-report",
		"--address", "", // no REST API server (and no port clashes between runs)
		"--log-format", "json",
		"--console-output", ConsoleFile,
		"--system-tags", joinComma(SystemTags),
		"--include-system-env-vars=true", // the environment below is built from scratch
	}
	if in.UserAgent != "" {
		args = append(args, "--user-agent", in.UserAgent)
	}
	if in.Mode == domain.RunKindLoad {
		args = append(args, "--out", "json="+MetricsFile)
	}
	for _, c := range in.BlockedCIDRs {
		args = append(args, "--blacklist-ip", c)
	}
	args = append(args, EntryFile)

	return Plan{
		Config: cfgJSON, Args: args, Env: env, Timeout: timeout,
		Redactor: redact.New(secretValues, basics...),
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

func mapKeys(m map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

func joinComma(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += ","
		}
		out += v
	}
	return out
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
