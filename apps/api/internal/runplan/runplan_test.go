package runplan

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

func baseInputs() Inputs {
	req := domain.RequestSpec{Name: "r", URL: "{{baseUrl}}/echo", Method: "POST"}
	req.Normalize()
	return Inputs{
		Mode: domain.RunKindLoad,
		Request: domain.RunRequestSnapshot{
			Request:     req,
			Environment: &domain.EnvironmentSnapshot{Vars: map[string]string{"baseUrl": "http://127.0.0.1:8090"}, SecretKeys: []string{"apiToken"}},
			Auth:        &domain.AuthSnapshot{Type: domain.AuthTypeBasic, Config: json.RawMessage(`{"username":"testuser"}`), SecretKeys: []string{"password"}},
		},
		Load: domain.RunLoadSnapshot{
			Spec:       domain.LoadSpec{Executor: domain.ExecConstantVUs, VUs: 2, DurationSec: 10, ThinkTime: domain.ThinkTime{MinMs: 10, MaxMs: 20}},
			Thresholds: []domain.Threshold{{Metric: "http_req_duration", Stat: "p(95)", Op: "<", Value: 500, AbortOnFail: true}},
		},
		EnvSecrets:     map[string]string{"apiToken": "env-secret-value"},
		Auth:           map[string]string{"password": "auth-secret-value"},
		BlockedCIDRs:   []string{"169.254.0.0/16", "127.0.0.0/8"},
		MaxDebugBody:   1024,
		DebugTimeout:   30 * time.Second,
		MaxRunDuration: time.Hour,
		UserAgent:      "api-auto-test/test",
	}
}

func TestBuildKeepsSecretsOutOfConfigAndArgs(t *testing.T) {
	p, err := Build(baseInputs())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"env-secret-value", "auth-secret-value"} {
		if strings.Contains(string(p.Config), secret) || strings.Contains(strings.Join(p.Args, " "), secret) {
			t.Fatalf("secret %q leaked into config.json or argv", secret)
		}
		found := false
		for _, e := range p.Env {
			if strings.HasPrefix(e, "AAT_SECRET_") && strings.HasSuffix(e, "="+secret) {
				found = true
			}
		}
		if !found {
			t.Errorf("secret %q not passed via AAT_SECRET_* env: %v", secret, p.Env)
		}
	}
	// Only our variables: nothing inherited from the worker process.
	for _, e := range p.Env {
		if !strings.HasPrefix(e, "AAT_SECRET_") && e != "K6_NO_USAGE_REPORT=true" {
			t.Errorf("unexpected env var %q", e)
		}
	}
	// The redactor masks the secrets and the derived Basic credential.
	masked := p.Redactor.String("x env-secret-value auth-secret-value dGVzdHVzZXI6YXV0aC1zZWNyZXQtdmFsdWU=")
	if strings.Contains(masked, "secret-value") || strings.Contains(masked, "dGVzdHVz") {
		t.Errorf("redactor missed a secret: %q", masked)
	}

	var cfg EngineConfig
	if err := json.Unmarshal(p.Config, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.SecretVars["apiToken"] != "AAT_SECRET_V0" || cfg.Auth.SecretEnv["password"] != "AAT_SECRET_A0" {
		t.Errorf("secret env mapping = %v / %+v", cfg.SecretVars, cfg.Auth)
	}
	if cfg.Vars["baseUrl"] != "http://127.0.0.1:8090" || cfg.Request.URL != "{{baseUrl}}/echo" {
		t.Errorf("templates must stay intact: %+v", cfg)
	}
	if cfg.ThinkTime.MaxMs != 20 || cfg.NeedsBody {
		t.Errorf("thinkTime/needsBody = %+v / %v", cfg.ThinkTime, cfg.NeedsBody)
	}
}

func TestBuildArgs(t *testing.T) {
	p, err := Build(baseInputs())
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(p.Args, " ")
	for _, want := range []string{"--blacklist-ip 169.254.0.0/16", "--blacklist-ip 127.0.0.0/8", "--out json=metrics.json", "--address  ", "--console-output console.log", "--no-usage-report"} {
		if !strings.Contains(args, want) {
			t.Errorf("args missing %q: %s", want, args)
		}
	}
	if p.Args[len(p.Args)-1] != EntryFile {
		t.Errorf("entry file must be last: %v", p.Args)
	}
	// 10s + 30s default grace + 3m margin.
	if p.Timeout != 3*time.Minute+40*time.Second {
		t.Errorf("timeout = %s", p.Timeout)
	}

	in := baseInputs()
	in.BlockedCIDRs = nil
	in.Load.Spec = domain.LoadSpec{Executor: domain.ExecConstantVUs, VUs: 1, DurationSec: 7200}
	p, _ = Build(in)
	if strings.Contains(strings.Join(p.Args, " "), "--blacklist-ip") || p.Timeout != time.Hour {
		t.Errorf("no CIDRs / capped timeout expected: %v %s", p.Args, p.Timeout)
	}
}

func TestBuildDebugMode(t *testing.T) {
	in := baseInputs()
	in.Mode = domain.RunKindDebug
	p, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	var cfg EngineConfig
	_ = json.Unmarshal(p.Config, &cfg)
	sc := cfg.Options["scenarios"].(map[string]any)["main"].(map[string]any)
	if sc["executor"] != "per-vu-iterations" || sc["iterations"] != float64(1) || sc["vus"] != float64(1) {
		t.Errorf("debug scenario = %v", sc)
	}
	if _, ok := cfg.Options["thresholds"]; ok || !cfg.NeedsBody || cfg.Debug.MaxBodyBytes != 1024 {
		t.Errorf("debug options = %+v", cfg)
	}
	if slices.Contains(p.Args, "--out") || p.Timeout != 40*time.Second {
		t.Errorf("debug args/timeout = %v %s", p.Args, p.Timeout)
	}
}

func TestBuildRejectsUnsupported(t *testing.T) {
	in := baseInputs()
	in.Request.Auth.Type = domain.AuthTypeOAuth2ClientCredentials
	if _, err := Build(in); err == nil {
		t.Error("oauth2 should not be supported yet")
	}
	in = baseInputs()
	in.Request.Request.Protocol = domain.ProtocolGraphQL
	if _, err := Build(in); err == nil {
		t.Error("graphql should not be supported yet")
	}
}

func TestScenarioAndThresholds(t *testing.T) {
	tests := []struct {
		spec domain.LoadSpec
		want map[string]any
	}{
		{domain.LoadSpec{Executor: domain.ExecConstantVUs, VUs: 5, DurationSec: 30}, map[string]any{"vus": 5, "duration": "30s"}},
		{domain.LoadSpec{Executor: domain.ExecRampingVUs, StartVUs: 1, Stages: []domain.Stage{{DurationSec: 10, Target: 50}}, GracefulStopSec: 5},
			map[string]any{"startVUs": 1, "gracefulStop": "5s"}},
		{domain.LoadSpec{Executor: domain.ExecConstantArrivalRate, Rate: 100, TimeUnitSec: 1, DurationSec: 60, PreAllocatedVUs: 10, MaxVUs: 20},
			map[string]any{"rate": 100, "timeUnit": "1s", "duration": "60s", "preAllocatedVUs": 10, "maxVUs": 20}},
		{domain.LoadSpec{Executor: domain.ExecSharedIterations, VUs: 2, Iterations: 10, MaxDurationSec: 30},
			map[string]any{"vus": 2, "iterations": 10, "maxDuration": "30s"}},
	}
	for _, tt := range tests {
		sc, err := Scenario(tt.spec)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range tt.want {
			if sc[k] != v {
				t.Errorf("%s: %s = %v, want %v", tt.spec.Executor, k, sc[k], v)
			}
		}
	}
	if _, err := Scenario(domain.LoadSpec{Executor: "externally-controlled"}); err == nil {
		t.Error("unknown executor accepted")
	}

	th := Thresholds([]domain.Threshold{
		{Metric: "http_req_duration", Stat: "p(95)", Op: "<", Value: 500},
		{Metric: "http_req_duration", Stat: "avg", Op: "<", Value: 200, AbortOnFail: true},
		{Metric: "http_req_failed", Stat: "rate", Op: "<", Value: 0.01},
	})
	if len(th["http_req_duration"]) != 2 || th["http_req_duration"][0]["threshold"] != "p(95)<500" || th["http_req_failed"][0]["threshold"] != "rate<0.01" {
		t.Errorf("thresholds = %v", th)
	}
	if th["http_req_duration"][1]["abortOnFail"] != true || th["http_req_duration"][1]["delayAbortEval"] != "5s" {
		t.Errorf("abortOnFail = %v", th["http_req_duration"][1])
	}
}
