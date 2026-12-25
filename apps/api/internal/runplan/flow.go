package runplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/redact"
)

// FlowInputs are everything BuildFlow needs. Secret values are only placed in Env.
type FlowInputs struct {
	// Base carries what all steps share: the environment and the allowed hosts.
	Base           domain.RunRequestSnapshot
	Flow           domain.FlowRunSnapshot
	EnvSecrets     map[string]string            // environment secret variables by key
	AuthSecrets    map[uint64]map[string]string // auth profile secrets by profile id
	BlockedCIDRs   []string
	LoopbackIP     string
	MaxBody        int // bytes of a request or response body to keep, per step
	MaxRunDuration time.Duration
	UserAgent      string
}

// EngineFlowConfig is config.json of a flow run, read by k6/engine/flow.js.
type EngineFlowConfig struct {
	Version      int               `json:"version"`
	Mode         domain.RunKind    `json:"mode"`
	Vars         map[string]string `json:"vars"`
	SecretVars   map[string]string `json:"secretVars"` // variable name → env var name
	Auths        []*EngineAuth     `json:"auths"`      // one per auth profile
	Steps        []EngineFlowStep  `json:"steps"`
	Debug        EngineDebug       `json:"debug"`
	Options      map[string]any    `json:"options"`
	AllowedHosts []string          `json:"allowedHosts"`
}

// EngineFlowStep is one step of EngineFlowConfig.
type EngineFlowStep struct {
	Request      domain.RequestSpec    `json:"request"`
	Auth         *int                  `json:"auth"`  // index into auths
	Hooks        bool                  `json:"hooks"` // step-N/hooks.js exists
	OnFailure    domain.FlowOnFailure  `json:"onFailure"`
	DelayMs      int                   `json:"delayMs"`
	Retries      int                   `json:"retries"`
	RetryDelayMs int                   `json:"retryDelayMs"`
	Inputs       []domain.FlowRunInput `json:"inputs"`
}

// FlowTimeLimit is how long a flow run may take.
func FlowTimeLimit(snap domain.FlowRunSnapshot, maxRunDuration time.Duration) time.Duration {
	limit := time.Duration(snap.TimeLimitSec) * time.Second
	if maxRunDuration > 0 && limit > maxRunDuration {
		limit = maxRunDuration
	}
	return limit
}

// BuildFlow assembles the plan of a flow run: one k6 process that runs every
// step once, in order, in a single virtual user.
func BuildFlow(in FlowInputs) (Plan, error) {
	if len(in.Flow.Steps) == 0 {
		return Plan{}, errors.New("the flow has no steps")
	}
	limit := FlowTimeLimit(in.Flow, in.MaxRunDuration)
	if limit <= 0 {
		return Plan{}, errors.New("the flow has no time limit")
	}
	secrets := newSecretEnv()
	cfg := EngineFlowConfig{
		Version: 1, Mode: domain.RunKindFlow, Auths: []*EngineAuth{}, AllowedHosts: in.Base.AllowedHosts,
		Debug: EngineDebug{MaxBodyBytes: in.MaxBody, MaxBinaryBytes: in.MaxBody, Send: true},
	}
	cfg.Vars, cfg.SecretVars = secrets.variables(in.Base.Environment, in.EnvSecrets)

	profiles := map[uint64]int{} // profile id → index in cfg.Auths
	insecure := false
	for i, st := range in.Flow.Steps {
		req := withDefaultChecks(st.Request)
		if req.Protocol != domain.ProtocolREST && req.Protocol != domain.ProtocolGraphQL {
			return Plan{}, fmt.Errorf("%q: %s requests cannot run in a flow", req.Name, req.Protocol)
		}
		step := EngineFlowStep{
			Hooks: req.HooksScript != nil, OnFailure: st.OnFailure, DelayMs: st.DelayMs,
			Retries: st.Retries, RetryDelayMs: st.RetryDelayMs, Inputs: st.Inputs,
		}
		for _, m := range st.Inputs {
			if m.FromStep < 0 || m.FromStep >= i {
				return Plan{}, fmt.Errorf("%q takes a value from a step that does not run before it", req.Name)
			}
		}
		if st.Auth != nil && st.Auth.Type != domain.AuthTypeNone {
			idx, ok := profiles[st.Auth.ProfileID]
			if !ok {
				idx = len(cfg.Auths)
				auth, err := secrets.auth(st.Auth, in.AuthSecrets[st.Auth.ProfileID], fmt.Sprintf("AAT_SECRET_P%d_", idx))
				if err != nil {
					return Plan{}, err
				}
				profiles[st.Auth.ProfileID] = idx
				cfg.Auths = append(cfg.Auths, auth)
			}
			step.Auth = &idx
		}
		req.HooksScript = nil // in step-N/hooks.js
		step.Request = req
		insecure = insecure || req.InsecureSkipTLS
		cfg.Steps = append(cfg.Steps, step)
	}

	// k6 has one TLS setting per process, so a step that skips verification
	// switches it off for the whole flow.
	cfg.Options = k6Options(insecure, in.LoopbackIP)
	cfg.Options["scenarios"] = map[string]any{"flow": map[string]any{
		"executor": domain.ExecPerVUIterations, "vus": 1, "iterations": 1,
		"maxDuration": seconds(max(int(limit.Seconds()), 1)), "gracefulStop": "0s",
	}}
	cfgJSON, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return Plan{}, fmt.Errorf("encode engine config: %w", err)
	}
	return Plan{
		Config: cfgJSON, Args: k6Args(FlowFile, in.UserAgent, in.BlockedCIDRs, false), Env: secrets.env,
		Timeout:  limit + 30*time.Second, // k6 stops the flow itself; this catches a hung process
		Redactor: redact.New(secrets.values, secrets.basics...),
	}, nil
}
