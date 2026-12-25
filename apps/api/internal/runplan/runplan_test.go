package runplan

import (
	"encoding/json"
	"maps"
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
	if _, ok := cfg.Options["thresholds"]; ok || !cfg.NeedsBody || cfg.Debug.MaxBodyBytes != 1024 || cfg.Debug.MaxBinaryBytes != domain.DefaultMaxDebugBinaryBytes {
		t.Errorf("debug options = %+v", cfg)
	}
	if slices.Contains(p.Args, "--out") || p.Timeout != 40*time.Second {
		t.Errorf("debug args/timeout = %v %s", p.Args, p.Timeout)
	}
}

func TestBuildRejectsUnsupported(t *testing.T) {
	in := baseInputs()
	in.Request.Request.Protocol = domain.Protocol("smtp")
	if _, err := Build(in); err == nil {
		t.Error("an unknown protocol must be refused")
	}
	// WebSocket sessions run in this version.
	in = baseInputs()
	in.Request.Request.Protocol = domain.ProtocolWebSocket
	if _, err := Build(in); err != nil {
		t.Errorf("websocket: %v", err)
	}
	// GraphQL runs, and without checks it gets the default: 2xx and no errors field.
	in = baseInputs()
	in.Request.Request.Protocol = domain.ProtocolGraphQL
	in.Request.Request.GraphQL = &domain.GraphQL{Query: "{ hello }"}
	p, err := Build(in)
	if err != nil {
		t.Fatalf("graphql: %v", err)
	}
	var cfg EngineConfig
	if err := json.Unmarshal(p.Config, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Request.Checks) != 2 || cfg.Request.Checks[1].Type != domain.CheckGraphQLNoErrors || !cfg.NeedsBody {
		t.Errorf("graphql default checks = %+v needsBody=%v", cfg.Request.Checks, cfg.NeedsBody)
	}
	in = baseInputs()
	in.Request.Auth.Type = domain.AuthType("kerberos")
	if _, err := Build(in); err == nil {
		t.Error("an unknown auth type must be rejected")
	}
}

func TestEveryAuthTypeKeepsSecretsOutOfConfigAndArgs(t *testing.T) {
	tests := []struct {
		name    string
		typ     domain.AuthType
		config  string
		secrets map[string]string
		// a transformation of the secrets that appears on the wire and must be masked
		wire []string
	}{
		{"bearer", domain.AuthTypeBearer, `{"prefix":"Bearer","headerName":"Authorization"}`, map[string]string{"token": "tok-secret-1"}, nil},
		{"digest", domain.AuthTypeDigest, `{"username":"ann"}`, map[string]string{"password": "digest-pw-2"}, []string{"http://ann:digest-pw-2@h/", "http://ann:digest-pw-2%40x@h/"}},
		{"oauth2 client credentials", domain.AuthTypeOAuth2ClientCredentials, `{"tokenUrl":"{{baseUrl}}/t","clientId":"cid","clientAuth":"basic"}`,
			map[string]string{"clientSecret": "client-secret-3"}, []string{"Basic Y2lkOmNsaWVudC1zZWNyZXQtMw=="}},
		{"oauth2 password", domain.AuthTypeOAuth2Password, `{"tokenUrl":"{{baseUrl}}/t","clientId":"cid","username":"ann","clientAuth":"body"}`,
			map[string]string{"password": "user-pw-4", "clientSecret": "client-secret-5"}, []string{"grant_type=password&password=user-pw-4"}},
		{"login flow", domain.AuthTypeLoginFlow, `{"request":{"method":"POST","url":"{{baseUrl}}/login","bodyType":"json","body":"{{$auth.pass}}"},"extract":{"from":"json","path":"$.t"},"apply":{"as":"bearer"},"scope":"once"}`,
			map[string]string{"pass": "login-pw-6", "user": "login-user-7"}, nil},
		{"cookie session", domain.AuthTypeCookieSession, `{"login":{"method":"POST","url":"{{baseUrl}}/login","bodyType":"json","body":"{{$auth.pass}}"}}`,
			map[string]string{"pass": "cookie-pw-8"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := baseInputs()
			in.Request.Auth = &domain.AuthSnapshot{Type: tt.typ, Config: json.RawMessage(tt.config)}
			in.Auth = tt.secrets
			p, err := Build(in)
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range tt.secrets {
				if strings.Contains(string(p.Config), v) || strings.Contains(strings.Join(p.Args, " "), v) {
					t.Errorf("secret %q leaked into config.json or argv", v)
				}
				if got := p.Redactor.String("x " + v + " y"); strings.Contains(got, v) {
					t.Errorf("redactor missed %q: %q", v, got)
				}
			}
			for _, w := range tt.wire {
				for _, v := range tt.secrets {
					if got := p.Redactor.String(w); strings.Contains(got, v) {
						t.Errorf("wire form %q still contains %q after masking: %q", w, v, got)
					}
				}
				if got := p.Redactor.String(w); strings.Contains(w, "Basic ") && strings.Contains(got, "Y2lkOm") {
					t.Errorf("derived Basic credential not masked: %q", got)
				}
			}
			var cfg EngineConfig
			if err := json.Unmarshal(p.Config, &cfg); err != nil {
				t.Fatal(err)
			}
			if cfg.Auth == nil || cfg.Auth.Type != tt.typ || len(cfg.Auth.SecretEnv) != len(tt.secrets) {
				t.Errorf("engine auth = %+v", cfg.Auth)
			}
			// Free-form secret names are reachable only through the env var mapping.
			for name, env := range cfg.Auth.SecretEnv {
				if !strings.HasPrefix(env, "AAT_SECRET_A") || strings.Contains(env, name) {
					t.Errorf("secret %q maps to %q", name, env)
				}
			}
		})
	}
}

func TestCookiesPersistOnlyForCookieSessions(t *testing.T) {
	has := func(p Plan) bool {
		var cfg EngineConfig
		if err := json.Unmarshal(p.Config, &cfg); err != nil {
			t.Fatal(err)
		}
		v, ok := cfg.Options["noCookiesReset"]
		return ok && v == true
	}
	in := baseInputs()
	in.Request.Auth = &domain.AuthSnapshot{Type: domain.AuthTypeCookieSession, Config: json.RawMessage(`{}`)}
	p, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if !has(p) {
		t.Error("a cookie session must keep its cookies across iterations")
	}
	for _, typ := range []domain.AuthType{domain.AuthTypeBasic, domain.AuthTypeLoginFlow, domain.AuthTypeNone} {
		in := baseInputs()
		in.Request.Auth = &domain.AuthSnapshot{Type: typ, Config: json.RawMessage(`{"username":"u","request":{"url":"x"},"extract":{"from":"json","path":"$.t"},"apply":{"as":"bearer"}}`)}
		p, err := Build(in)
		if err != nil {
			t.Fatal(err)
		}
		if has(p) {
			t.Errorf("%s must not change cookie handling", typ)
		}
	}
}

func TestAuthTestOnlyInDebugMode(t *testing.T) {
	for _, tt := range []struct {
		mode domain.RunKind
		want bool
	}{{domain.RunKindDebug, true}, {domain.RunKindLoad, false}} {
		in := baseInputs()
		in.Mode, in.AuthTest = tt.mode, true
		p, err := Build(in)
		if err != nil {
			t.Fatal(err)
		}
		var cfg EngineConfig
		if err := json.Unmarshal(p.Config, &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.AuthTest != tt.want {
			t.Errorf("mode %s: authTest = %v, want %v", tt.mode, cfg.AuthTest, tt.want)
		}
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

func TestBuildKeepsTheScriptOutOfTheConfig(t *testing.T) {
	in := baseInputs()
	script := "export function beforeRequest(ctx) { return { vars: { marker: 'script-body-marker' } }; }"
	in.Request.Request.HooksScript = &script
	p, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	// hooks.js carries the script verbatim; duplicating it in config.json would only bloat it.
	if strings.Contains(string(p.Config), "script-body-marker") {
		t.Error("the hooks script was copied into config.json")
	}
	if in.Request.Request.HooksScript == nil || *in.Request.Request.HooksScript != script {
		t.Error("Build must not modify the caller's snapshot")
	}
}

func TestBuildDatasetConfigAndMasking(t *testing.T) {
	in := baseInputs()
	in.Request.Dataset = &domain.DatasetSnapshot{ID: 4, Name: "accounts", Strategy: "per-vu", OnExhausted: "stop", Columns: []string{"username", "password"}, Rows: 3}
	in.DatasetSecrets = []string{"alice-pw-1", "bob-pw-2"}
	p, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	var cfg EngineConfig
	if err := json.Unmarshal(p.Config, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Dataset == nil || cfg.Dataset.Strategy != "per-vu" || cfg.Dataset.Rows != 3 || len(cfg.Dataset.Columns) != 2 {
		t.Errorf("dataset config = %+v", cfg.Dataset)
	}
	// Dataset content never goes into the config or the command line, but credential-like values are masked in output.
	for _, v := range in.DatasetSecrets {
		if strings.Contains(string(p.Config), v) || strings.Contains(strings.Join(p.Args, " "), v) {
			t.Errorf("dataset value %q leaked into config.json or argv", v)
		}
		if got := p.Redactor.String("password=" + v); strings.Contains(got, v) {
			t.Errorf("redactor missed dataset value %q: %q", v, got)
		}
	}
	// A run without a dataset has no dataset section.
	p, err = Build(baseInputs())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(p.Config), `"dataset"`) {
		t.Error("dataset section present without a dataset")
	}
}

func TestBuildHostPolicy(t *testing.T) {
	hosts := func(in Inputs) any {
		p, err := Build(in)
		if err != nil {
			t.Fatal(err)
		}
		var raw map[string]any
		if err := json.Unmarshal(p.Config, &raw); err != nil {
			t.Fatal(err)
		}
		v, ok := raw["allowedHosts"]
		if !ok {
			t.Fatal("allowedHosts must always be present (null = unrestricted)")
		}
		return v
	}
	if v := hosts(baseInputs()); v != nil {
		t.Errorf("without a policy allowedHosts = %v, want null", v)
	}
	in := baseInputs()
	in.AllowedHosts = []string{"api.example.com", "127.0.0.1"}
	list, ok := hosts(in).([]any)
	if !ok || len(list) != 2 || list[0] != "api.example.com" {
		t.Errorf("allowedHosts = %v", list)
	}
}

func TestBuildDryRunAndIterations(t *testing.T) {
	scenarioOf := func(p Plan) map[string]any {
		var cfg EngineConfig
		if err := json.Unmarshal(p.Config, &cfg); err != nil {
			t.Fatal(err)
		}
		sc, ok := cfg.Options["scenarios"].(map[string]any)
		if !ok {
			t.Fatal("no scenarios")
		}
		main, _ := sc["main"].(map[string]any)
		return main
	}
	in := baseInputs()
	in.Mode, in.DryRun, in.Iterations = domain.RunKindDebug, true, 3
	p, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	var cfg EngineConfig
	_ = json.Unmarshal(p.Config, &cfg)
	if cfg.Debug.Send || scenarioOf(p)["iterations"] != float64(3) || scenarioOf(p)["vus"] != float64(1) {
		t.Errorf("dry run: send=%v scenario=%v", cfg.Debug.Send, scenarioOf(p))
	}

	in.DryRun, in.Iterations = false, 0
	p, _ = Build(in)
	_ = json.Unmarshal(p.Config, &cfg)
	if !cfg.Debug.Send || scenarioOf(p)["iterations"] != float64(1) {
		t.Errorf("default debug run: send=%v scenario=%v", cfg.Debug.Send, scenarioOf(p))
	}
}

func TestBuildLoopbackRedirect(t *testing.T) {
	for _, tc := range []struct {
		name string
		ip   string
		want map[string]string
	}{
		{"unset leaves localhost alone", "", nil},
		{"set redirects both spellings", "192.168.65.254",
			map[string]string{"localhost": "192.168.65.254", "127.0.0.1": "192.168.65.254"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := Build(Inputs{
				Mode: domain.RunKindDebug, LoopbackIP: tc.ip, DebugTimeout: time.Second,
				Request: domain.RunRequestSnapshot{Request: domain.RequestSpec{
					Protocol: domain.ProtocolREST, Method: "GET", URL: "http://localhost:8090/items",
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			var cfg struct {
				Options struct {
					Hosts map[string]string `json:"hosts"`
				} `json:"options"`
			}
			if err := json.Unmarshal(p.Config, &cfg); err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(cfg.Options.Hosts, tc.want) {
				t.Errorf("hosts = %v, want %v", cfg.Options.Hosts, tc.want)
			}
		})
	}
}

func TestBuildLiteralBody(t *testing.T) {
	for _, literal := range []bool{false, true} {
		in := baseInputs()
		in.Mode, in.Request.LiteralBody = domain.RunKindDebug, literal
		p, err := Build(in)
		if err != nil {
			t.Fatal(err)
		}
		var cfg EngineConfig
		if err := json.Unmarshal(p.Config, &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.LiteralBody != literal || strings.Contains(string(p.Config), "literalBody") != literal {
			t.Errorf("literalBody %v: config = %s", literal, p.Config)
		}
	}
}
