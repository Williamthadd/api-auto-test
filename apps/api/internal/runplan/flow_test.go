package runplan

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

func flowInputs() FlowInputs {
	req := func(name string) domain.RequestSpec {
		r := domain.RequestSpec{Name: name, URL: "{{baseUrl}}/" + name}
		r.Normalize()
		return r
	}
	basic := &domain.AuthSnapshot{ProfileID: 7, Type: domain.AuthTypeBasic, Config: json.RawMessage(`{"username":"u"}`), SecretKeys: []string{"password"}}
	bearer := &domain.AuthSnapshot{ProfileID: 9, Type: domain.AuthTypeBearer, Config: json.RawMessage(`{}`), SecretKeys: []string{"token"}}
	script := "export function beforeRequest() { return {}; }"
	scripted := req("scripted")
	scripted.HooksScript = &script
	insecure := req("insecure")
	insecure.InsecureSkipTLS = true
	gql := domain.RequestSpec{Name: "gql", Protocol: domain.ProtocolGraphQL, URL: "{{baseUrl}}/graphql", GraphQL: &domain.GraphQL{Query: "{ a }"}}
	gql.Normalize()
	return FlowInputs{
		Base: domain.RunRequestSnapshot{
			Environment:  &domain.EnvironmentSnapshot{Vars: map[string]string{"baseUrl": "http://127.0.0.1:8090"}, SecretKeys: []string{"apiToken"}},
			AllowedHosts: []string{"127.0.0.1"},
		},
		Flow: domain.FlowRunSnapshot{TimeLimitSec: 120, Steps: []domain.FlowRunStep{
			{Request: req("a"), Auth: basic, OnFailure: domain.FlowStop},
			{Request: scripted, Auth: bearer, Inputs: []domain.FlowRunInput{{FromStep: 0, FlowMapping: domain.FlowMapping{From: "status", To: "query", Name: "s"}}}},
			{Request: gql, Auth: basic, Retries: 2, RetryDelayMs: 500},
			{Request: insecure},
		}},
		EnvSecrets:   map[string]string{"apiToken": "env-secret-value"},
		AuthSecrets:  map[uint64]map[string]string{7: {"password": "basic-secret-value"}, 9: {"token": "bearer-secret-value"}},
		BlockedCIDRs: []string{"169.254.0.0/16"}, MaxBody: 1024, MaxRunDuration: time.Hour, UserAgent: "api-auto-test/test",
	}
}

func TestBuildFlow(t *testing.T) {
	p, err := BuildFlow(flowInputs())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"env-secret-value", "basic-secret-value", "bearer-secret-value"} {
		if strings.Contains(string(p.Config), secret) || strings.Contains(strings.Join(p.Args, " "), secret) {
			t.Errorf("secret %q leaked into config.json or argv", secret)
		}
		if n := strings.Count(strings.Join(p.Env, "\n"), "="+secret); n != 1 {
			t.Errorf("secret %q is in %d env vars, want 1", secret, n)
		}
		if strings.Contains(p.Redactor.String("x "+secret), secret) {
			t.Errorf("redactor missed %q", secret)
		}
	}
	for _, e := range p.Env {
		if !strings.HasPrefix(e, "AAT_SECRET_") && e != "K6_NO_USAGE_REPORT=true" {
			t.Errorf("unexpected env var %q", e)
		}
	}
	if p.Args[len(p.Args)-1] != FlowFile || !slices.Contains(p.Args, "--blacklist-ip") || slices.Contains(p.Args, "--out") {
		t.Errorf("args = %v", p.Args)
	}
	if p.Timeout != 150*time.Second {
		t.Errorf("timeout = %s", p.Timeout)
	}
	var cfg EngineFlowConfig
	if err := json.Unmarshal(p.Config, &cfg); err != nil {
		t.Fatal(err)
	}
	// Steps with the same profile share one auth, so the engine logs in once.
	if len(cfg.Auths) != 2 || *cfg.Steps[0].Auth != 0 || *cfg.Steps[1].Auth != 1 || *cfg.Steps[2].Auth != 0 || cfg.Steps[3].Auth != nil {
		t.Errorf("auths = %d, steps = %+v", len(cfg.Auths), cfg.Steps)
	}
	if cfg.Steps[0].Hooks || !cfg.Steps[1].Hooks || strings.Contains(string(p.Config), "beforeRequest") {
		t.Error("scripts belong in step-N/hooks.js, with only a flag in config.json")
	}
	if len(cfg.Steps[2].Request.Checks) != 2 || cfg.Steps[2].Retries != 2 || cfg.Steps[1].Inputs[0].Name != "s" {
		t.Errorf("steps = %+v", cfg.Steps)
	}
	if cfg.Options["insecureSkipTLSVerify"] != true || cfg.AllowedHosts[0] != "127.0.0.1" || cfg.Mode != domain.RunKindFlow {
		t.Errorf("config = %+v", cfg)
	}
	sc := cfg.Options["scenarios"].(map[string]any)["flow"].(map[string]any)
	if sc["vus"] != 1.0 || sc["iterations"] != 1.0 || sc["maxDuration"] != "120s" || sc["gracefulStop"] != "0s" {
		t.Errorf("scenario = %v", sc)
	}
}

func TestBuildFlowRefusals(t *testing.T) {
	for name, change := range map[string]func(*FlowInputs){
		"no steps":            func(in *FlowInputs) { in.Flow.Steps = nil },
		"no time limit":       func(in *FlowInputs) { in.Flow.TimeLimitSec = 0 },
		"websocket":           func(in *FlowInputs) { in.Flow.Steps[0].Request.Protocol = domain.ProtocolWebSocket },
		"value from itself":   func(in *FlowInputs) { in.Flow.Steps[1].Inputs[0].FromStep = 1 },
		"value from later on": func(in *FlowInputs) { in.Flow.Steps[1].Inputs[0].FromStep = 3 },
	} {
		in := flowInputs()
		change(&in)
		if _, err := BuildFlow(in); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	in := flowInputs()
	in.MaxRunDuration = 10 * time.Second
	if p, err := BuildFlow(in); err != nil || p.Timeout != 40*time.Second {
		t.Errorf("MAX_RUN_DURATION is not applied: %v, %v", p.Timeout, err)
	}
}
