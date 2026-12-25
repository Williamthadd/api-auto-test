package domain

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func fieldsOf(err error) []string {
	var ve *ValidationError
	if !errors.As(err, &ve) {
		return nil
	}
	out := make([]string, len(ve.Fields))
	for i, f := range ve.Fields {
		out[i] = f.Field
	}
	return out
}

func TestValidatorMerge(t *testing.T) {
	var inner Validator
	inner.Addf("vus", "bad")
	inner.Addf("[2].key", "bad")
	inner.Addf("", "whole")
	var v Validator
	v.Merge("spec", inner.Err())
	v.Merge("x", errors.New("plain"))
	v.Merge("y", nil)
	got := fieldsOf(v.Err())
	want := []string{"spec.vus", "spec[2].key", "spec", "x"}
	if !slices.Equal(got, want) {
		t.Fatalf("fields = %v, want %v", got, want)
	}
	if !errors.Is(v.Err(), ErrInvalid) {
		t.Fatal("validation errors must match ErrInvalid")
	}
}

func TestErrorKinds(t *testing.T) {
	for _, tc := range []struct {
		err  error
		kind error
	}{
		{NotFound("request"), ErrNotFound},
		{Conflict("dup %d", 1), ErrConflict},
		{Forbidden("no"), ErrForbidden},
		{Invalid("f", "bad"), ErrInvalid},
	} {
		if !errors.Is(tc.err, tc.kind) {
			t.Errorf("%v is not %v", tc.err, tc.kind)
		}
	}
	if NotFound("request").Error() != "request not found" {
		t.Error("NotFound message")
	}
}

func TestRoles(t *testing.T) {
	tests := []struct {
		role Role
		min  Role
		ok   bool
	}{
		{RoleOwner, RoleEditor, true}, {RoleEditor, RoleEditor, true}, {RoleViewer, RoleEditor, false},
		{RoleViewer, RoleViewer, true}, {Role("x"), RoleViewer, false}, {RoleOwner, Role("x"), false},
	}
	for _, tt := range tests {
		if got := tt.role.AtLeast(tt.min); got != tt.ok {
			t.Errorf("%s.AtLeast(%s) = %v", tt.role, tt.min, got)
		}
		err := Actor{Role: tt.role}.Require(tt.min)
		if (err == nil) != tt.ok || (err != nil && !errors.Is(err, ErrForbidden)) {
			t.Errorf("Require(%s) by %s = %v", tt.min, tt.role, err)
		}
	}
}

func TestValidateTargetURL(t *testing.T) {
	tests := []struct {
		url     string
		schemes []string
		ok      bool
	}{
		{"https://api.example.com/x?y=1", []string{"https", "http"}, true},
		{"http://localhost:8090/echo", []string{"https", "http"}, true},
		{"{{baseUrl}}/users", []string{"https", "http"}, true},
		{"https://{{host}}/x", []string{"https", "http"}, true},
		{"wss://echo.example.com", []string{"wss", "ws"}, true},
		{"", []string{"https"}, false},
		{"ftp://example.com", []string{"https", "http"}, false},
		{"https://example.com", []string{"wss", "ws"}, false},
		{"/relative", []string{"https"}, false},
		{"https://exa mple.com", []string{"https"}, false},
		{"{{unclosed", []string{"https"}, false},
		{"https://example.com/" + strings.Repeat("a", MaxURLLen), []string{"https"}, false},
	}
	for _, tt := range tests {
		var v Validator
		ValidateTargetURL(&v, "url", tt.url, tt.schemes...)
		if v.Valid() != tt.ok {
			t.Errorf("ValidateTargetURL(%q) valid=%v, want %v (%v)", tt.url, v.Valid(), tt.ok, v.Err())
		}
	}
}

func TestValidateKVs(t *testing.T) {
	tests := []struct {
		name string
		kind KVKind
		kvs  []KV
		want []string
	}{
		{"valid headers", KVHeader, []KV{{"Content-Type", "application/json", true}, {"X-{{name}}", "v", true}}, nil},
		{"disabled drafts may be empty", KVHeader, []KV{{"", "", false}}, nil},
		{"enabled needs key", KVQuery, []KV{{"", "v", true}}, []string{"q[0].key"}},
		{"bad header name", KVHeader, []KV{{"Bad Header", "v", true}}, []string{"q[0].key"}},
		{"header injection", KVHeader, []KV{{"X", "a\r\nEvil: 1", true}}, []string{"q[0]"}},
		{"injection even when disabled", KVHeader, []KV{{"X", "a\nb", false}}, []string{"q[0]"}},
		{"query values may contain newlines", KVQuery, []KV{{"q", "a\nb", true}}, nil},
		{"bad cookie name", KVCookie, []KV{{"a=b", "v", true}}, []string{"q[0].key"}},
		{"too long value", KVQuery, []KV{{"k", strings.Repeat("x", MaxKVValueBytes+1), true}}, []string{"q[0].value"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var v Validator
			ValidateKVs(&v, "q", tt.kvs, tt.kind)
			if got := fieldsOf(v.Err()); !slices.Equal(got, tt.want) {
				t.Errorf("fields = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestValidJSONPath(t *testing.T) {
	for p, ok := range map[string]bool{
		"$": true, "$.a": true, "$.data.items[0].id": true, "$['weird key']": true, "$.a_b-c$": true,
		"a.b": false, "$..a": false, "$.a[*]": false, "$[-1]": false, "$.": false, "": false,
	} {
		if ValidJSONPath(p) != ok {
			t.Errorf("ValidJSONPath(%q) = %v", p, !ok)
		}
	}
}

func TestRequestSpec(t *testing.T) {
	lim := DefaultLimits()
	base := func() RequestSpec {
		return RequestSpec{Name: "r", URL: "https://api.example.com"}
	}
	tests := []struct {
		name   string
		mutate func(*RequestSpec)
		want   []string // invalid fields; nil = valid
		check  func(t *testing.T, r RequestSpec)
	}{
		{name: "defaults", mutate: func(*RequestSpec) {}, check: func(t *testing.T, r RequestSpec) {
			if r.Protocol != ProtocolREST || r.Method != "GET" || r.BodyType != BodyNone || r.AuthMode != AuthModeInherit {
				t.Errorf("defaults = %+v", r)
			}
			if r.Settings != DefaultRequestSettings() || r.Headers == nil || r.Checks == nil {
				t.Errorf("settings/slices = %+v", r)
			}
		}},
		{name: "graphql forces POST and drops body", mutate: func(r *RequestSpec) {
			r.Protocol, r.Method, r.BodyType, r.Body = ProtocolGraphQL, "PUT", BodyRaw, new(string)
			r.GraphQL = &GraphQL{Query: "{ me { id } }"}
		}, check: func(t *testing.T, r RequestSpec) {
			if r.Method != "POST" || r.BodyType != BodyNone || r.Body != nil {
				t.Errorf("graphql = %+v", r)
			}
		}},
		{name: "graphql GET option", mutate: func(r *RequestSpec) {
			r.Protocol, r.GraphQL = ProtocolGraphQL, &GraphQL{Query: "{a}"}
			r.Settings = DefaultRequestSettings()
			r.Settings.GraphQLMethod = "get"
		}, check: func(t *testing.T, r RequestSpec) {
			if r.Method != "GET" {
				t.Errorf("method = %s", r.Method)
			}
		}},
		{name: "graphql needs query and object variables", mutate: func(r *RequestSpec) {
			r.Protocol, r.GraphQL = ProtocolGraphQL, &GraphQL{Variables: "[1]"}
		}, want: []string{"graphql.query", "graphql.variables"}},
		{name: "graphql templated variables accepted", mutate: func(r *RequestSpec) {
			r.Protocol, r.GraphQL = ProtocolGraphQL, &GraphQL{Query: "{a}", Variables: `{"id": {{id}}}`}
		}},
		{name: "graphql missing", mutate: func(r *RequestSpec) { r.Protocol = ProtocolGraphQL }, want: []string{"graphql"}},
		{name: "websocket needs ws scheme and config", mutate: func(r *RequestSpec) { r.Protocol = ProtocolWebSocket }, want: []string{"url", "ws"}},
		{name: "websocket hold mode", mutate: func(r *RequestSpec) {
			r.Protocol, r.URL = ProtocolWebSocket, "wss://x.example.com"
			r.WS = &WSConfig{SessionMode: "hold", Hold: &WSHold{Seconds: 30, EveryMs: 100, PayloadType: "text", Payload: "ping"}}
		}},
		{name: "websocket bad steps", mutate: func(r *RequestSpec) {
			r.Protocol, r.URL = ProtocolWebSocket, "ws://x.example.com"
			r.WS = &WSConfig{SessionMode: "steps", Subprotocols: []string{"bad proto"}, Steps: []WSStep{
				{Type: "send", PayloadType: "binary", Payload: "!!"},
				{Type: "expect", TimeoutMs: 0},
				{Type: "wait"},
				{Type: "expect", TimeoutMs: 10, Match: &WSMatch{Type: "jsonpath_equals", Path: "x"}},
			}}
		}, want: []string{"ws.subprotocols[0]", "ws.steps[0].payload", "ws.steps[1].timeoutMs", "ws.steps[1].match", "ws.steps[2].durationMs", "ws.steps[3].match.path", "ws.steps[3].match.equals"}},
		{name: "unknown method", mutate: func(r *RequestSpec) { r.Method = "fetch" }, want: []string{"method"}},
		{name: "binary body must be base64", mutate: func(r *RequestSpec) { r.BodyType, r.Body = BodyBinary, ptr("not base64!") }, want: []string{"body"}},
		{name: "file fields need multipart", mutate: func(r *RequestSpec) {
			r.BodyType, r.Form = BodyFormURLEncoded, []FormField{{Key: "f", Enabled: true, Type: "file", FileName: "a.txt", ContentBase64: "YQ=="}}
		}, want: []string{"form[0].type"}},
		{name: "multipart file", mutate: func(r *RequestSpec) {
			r.BodyType, r.Form = BodyMultipart, []FormField{{Key: "f", Enabled: true, Type: "file", FileName: "a.txt", ContentBase64: "YQ=="}, {Key: "t", Value: "v", Enabled: true}}
		}},
		{name: "path traversal file name", mutate: func(r *RequestSpec) {
			r.BodyType, r.Form = BodyMultipart, []FormField{{Key: "f", Enabled: true, Type: "file", FileName: "../etc/passwd", ContentBase64: "YQ=="}}
		}, want: []string{"form[0].fileName"}},
		{name: "checks", mutate: func(r *RequestSpec) {
			r.Checks = []Check{
				{Type: CheckStatusIn, Statuses: []int{200, 99}},
				{Type: CheckStatusRange, Min: 500, Max: 400},
				{Type: CheckResponseTimeLT},
				{Type: CheckBodyContains},
				{Type: CheckJSONPathEquals, Path: "$.ok", Equals: json.RawMessage("true")},
				{Type: "nope"},
			}
		}, want: []string{"checks[0].statuses", "checks[1]", "checks[2].maxMs", "checks[3].contains", "checks[5].type"}},
		{name: "profile mode needs id", mutate: func(r *RequestSpec) { r.AuthMode = AuthModeProfile }, want: []string{"authProfileId"}},
		{name: "non-profile mode drops id", mutate: func(r *RequestSpec) { r.AuthMode, r.AuthProfileID = AuthModeNone, ptr(uint64(3)) }, check: func(t *testing.T, r RequestSpec) {
			if r.AuthProfileID != nil {
				t.Error("id kept")
			}
		}},
		{name: "settings bounds", mutate: func(r *RequestSpec) {
			r.Settings = RequestSettings{TimeoutMs: 1, MaxRedirects: 99, GraphQLMethod: "POST"}
		}, want: []string{"settings.timeoutMs", "settings.maxRedirects"}},
		{name: "script size", mutate: func(r *RequestSpec) { r.HooksScript = ptr(strings.Repeat("x", lim.MaxScriptBytes+1)) }, want: []string{"hooksScript"}},
		{name: "blank script dropped", mutate: func(r *RequestSpec) { r.HooksScript = ptr("  \n") }, check: func(t *testing.T, r RequestSpec) {
			if r.HooksScript != nil {
				t.Error("blank script kept")
			}
		}},
		{name: "file script", mutate: func(r *RequestSpec) {
			r.FileScript = &FileScript{Language: FileScriptPython, Source: "def transform(rows, ctx):\n    return []\n"}
		}, check: func(t *testing.T, r RequestSpec) {
			if r.FileScript == nil || r.FileScript.Language != FileScriptPython {
				t.Errorf("file script = %+v", r.FileScript)
			}
		}},
		{name: "file script language and size", mutate: func(r *RequestSpec) {
			r.FileScript = &FileScript{Language: "ruby", Source: strings.Repeat("x", lim.MaxScriptBytes+1)}
		}, want: []string{"fileScript.language", "fileScript.source"}},
		{name: "blank file script dropped", mutate: func(r *RequestSpec) {
			r.FileScript = &FileScript{Language: FileScriptJavaScript, Source: " \n"}
		}, check: func(t *testing.T, r RequestSpec) {
			if r.FileScript != nil {
				t.Error("blank file script kept")
			}
		}},
		{name: "file script is for REST only", mutate: func(r *RequestSpec) {
			r.Protocol, r.GraphQL = ProtocolGraphQL, &GraphQL{Query: "{a}"}
			r.FileScript = &FileScript{Language: FileScriptJavaScript, Source: "x"}
		}, check: func(t *testing.T, r RequestSpec) {
			if r.FileScript != nil {
				t.Error("file script kept on a GraphQL request")
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := base()
			tt.mutate(&r)
			r.Normalize()
			err := r.Validate(lim)
			if got := fieldsOf(err); !slices.Equal(got, tt.want) {
				t.Fatalf("invalid fields = %v, want %v (err %v)", got, tt.want, err)
			}
			if tt.check != nil {
				tt.check(t, r)
			}
		})
	}
}

func TestRequestSettingsUnmarshalDefaults(t *testing.T) {
	var s RequestSettings
	if err := json.Unmarshal([]byte(`{"timeoutMs": 500}`), &s); err != nil {
		t.Fatal(err)
	}
	if s.TimeoutMs != 500 || !s.FollowRedirects || s.MaxRedirects != 10 || s.GraphQLMethod != "POST" {
		t.Fatalf("settings = %+v", s)
	}
	if err := json.Unmarshal([]byte(`{"bogus": 1}`), &s); err == nil {
		t.Fatal("unknown settings field accepted")
	}
}

func TestLoadSpec(t *testing.T) {
	tests := []struct {
		name     string
		spec     LoadSpec
		want     []string
		peak     int
		duration int
	}{
		{name: "constant-vus", spec: LoadSpec{Executor: ExecConstantVUs, VUs: 10, DurationSec: 30, Stages: []Stage{{1, 1}}}, peak: 10, duration: 30},
		{name: "ramping-vus", spec: LoadSpec{Executor: ExecRampingVUs, StartVUs: 5, Stages: []Stage{{10, 50}, {20, 20}}}, peak: 50, duration: 30},
		{name: "constant-arrival-rate defaults time unit", spec: LoadSpec{Executor: ExecConstantArrivalRate, Rate: 100, DurationSec: 60, PreAllocatedVUs: 10, MaxVUs: 20}, peak: 20, duration: 60},
		{name: "ramping-arrival-rate", spec: LoadSpec{Executor: ExecRampingArrivalRate, StartRate: 0, TimeUnitSec: 1, PreAllocatedVUs: 5, MaxVUs: 5, Stages: []Stage{{60, 200}}}, peak: 5, duration: 60},
		{name: "per-vu-iterations", spec: LoadSpec{Executor: ExecPerVUIterations, VUs: 3, Iterations: 10, MaxDurationSec: 120}, peak: 3, duration: 120},
		{name: "shared-iterations needs iterations >= vus", spec: LoadSpec{Executor: ExecSharedIterations, VUs: 10, Iterations: 5, MaxDurationSec: 10}, want: []string{"spec.iterations"}},
		{name: "unknown executor", spec: LoadSpec{Executor: "externally-controlled"}, want: []string{"spec.executor"}},
		{name: "zero values", spec: LoadSpec{Executor: ExecConstantVUs}, want: []string{"spec.vus", "spec.durationSec"}},
		{name: "arrival maxVus below preallocated", spec: LoadSpec{Executor: ExecConstantArrivalRate, Rate: 1, DurationSec: 1, PreAllocatedVUs: 10, MaxVUs: 5}, want: []string{"spec.maxVus"}},
		{name: "no stages", spec: LoadSpec{Executor: ExecRampingVUs}, want: []string{"spec.stages"}},
		{name: "too long overall", spec: LoadSpec{Executor: ExecRampingVUs, Stages: []Stage{{MaxLoadDurationSec, 1}, {1, 1}}}, want: []string{"spec"}},
		{name: "too many vus", spec: LoadSpec{Executor: ExecConstantVUs, VUs: MaxLoadVUs + 1, DurationSec: 1}, want: []string{"spec.vus"}},
		{name: "think time swapped is fixed up", spec: LoadSpec{Executor: ExecConstantVUs, VUs: 1, DurationSec: 1, ThinkTime: ThinkTime{MinMs: 500, MaxMs: 100}}, peak: 1, duration: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := LoadProfileSpec{Name: "p", Spec: tt.spec}
			p.Normalize()
			err := p.Validate()
			if got := fieldsOf(err); !slices.Equal(got, tt.want) {
				t.Fatalf("invalid = %v, want %v", got, tt.want)
			}
			if tt.want != nil {
				return
			}
			if p.Spec.PeakVUs() != tt.peak || p.Spec.TotalDurationSec() != tt.duration {
				t.Errorf("peak=%d duration=%d, want %d/%d", p.Spec.PeakVUs(), p.Spec.TotalDurationSec(), tt.peak, tt.duration)
			}
			if p.Spec.Executor == ExecConstantVUs && p.Spec.Stages != nil {
				t.Error("irrelevant stages kept")
			}
			if p.Spec.ThinkTime.MaxMs < p.Spec.ThinkTime.MinMs {
				t.Error("think time not normalized")
			}
			if p.Kind != KindCustom {
				t.Errorf("kind = %s", p.Kind)
			}
		})
	}
}

func TestThresholds(t *testing.T) {
	ok := []Threshold{
		{Metric: "http_req_duration", Stat: "p(99.9)", Op: "<", Value: 800},
		{Metric: "http_req_failed", Stat: "rate", Op: "<", Value: 0.01},
		{Metric: "http_reqs", Stat: "count", Op: ">=", Value: 100},
		{Metric: "vus", Stat: "value", Op: "<=", Value: 50},
		{Metric: "ws_expect_latency_ms", Stat: "med", Op: "<", Value: 20},
	}
	p := LoadProfileSpec{Name: "p", Spec: LoadSpec{Executor: ExecConstantVUs, VUs: 1, DurationSec: 1}, Thresholds: ok}
	p.Normalize()
	if err := p.Validate(); err != nil {
		t.Fatalf("valid thresholds rejected: %v", err)
	}
	if got := ok[0].Expression(); got != "p(99.9)<800" {
		t.Errorf("expression = %q", got)
	}
	if got := ok[1].Expression(); got != "rate<0.01" {
		t.Errorf("expression = %q", got)
	}
	for _, bad := range []Threshold{
		{Metric: "http_req_duration", Stat: "rate", Op: "<", Value: 1},
		{Metric: "http_req_duration", Stat: "p(101)", Op: "<", Value: 1},
		{Metric: "checks", Stat: "count", Op: "<", Value: 1},
		{Metric: "custom_metric", Stat: "avg", Op: "<", Value: 1},
		{Metric: "http_reqs", Stat: "count", Op: "<); exec(", Value: 1},
		{Metric: "http_reqs", Stat: "count", Op: "<", Value: -1},
	} {
		p.Thresholds = []Threshold{bad}
		if err := p.Validate(); err == nil {
			t.Errorf("threshold %+v accepted", bad)
		}
	}
}

func TestNormalizeAuthConfig(t *testing.T) {
	tests := []struct {
		typ    AuthType
		config string
		want   string // canonical JSON, "" = error
	}{
		{AuthTypeNone, `{}`, `{}`},
		{AuthTypeNone, ``, `{}`},
		{AuthTypeNone, `{"x":1}`, ""},
		{AuthTypeBearer, `{}`, `{"prefix":"Bearer","headerName":"Authorization"}`},
		{AuthTypeBearer, `{"headerName":"X Bad"}`, ""},
		{AuthTypeBasic, `{"username":"u"}`, `{"username":"u"}`},
		{AuthTypeBasic, `{}`, ""},
		{AuthTypeAPIKey, `{"name":"key"}`, `{"in":"header","name":"key"}`},
		{AuthTypeAPIKey, `{"in":"query","name":"api key"}`, `{"in":"query","name":"api key"}`},
		{AuthTypeOAuth2ClientCredentials, `{"tokenUrl":"https://a.example.com/t","clientId":"c"}`, `{"tokenUrl":"https://a.example.com/t","clientId":"c","clientAuth":"body"}`},
		{AuthTypeOAuth2ClientCredentials, `{"tokenUrl":"https://a.example.com/t","clientId":"c","username":"u"}`, ""},
		{AuthTypeOAuth2Password, `{"tokenUrl":"https://a.example.com/t","clientId":"c"}`, ""},
		{AuthTypeOAuth2Password, `{"tokenUrl":"https://a.example.com/t","clientId":"c","username":"u","extraParams":[{"key":"realm","value":"{{realm}}","enabled":true}]}`,
			`{"tokenUrl":"https://a.example.com/t","clientId":"c","username":"u","clientAuth":"body","extraParams":[{"key":"realm","value":"{{realm}}","enabled":true}]}`},
		{AuthTypeOAuth2Password, `{"tokenUrl":"https://a.example.com/t","clientId":"c","username":"u","extraParams":[{"key":"Password","value":"x","enabled":true}]}`, ""},
		{AuthTypeOAuth2Password, `{"tokenUrl":"https://a.example.com/t","clientId":"c","username":"u","extraParams":[{"key":" ","value":"x","enabled":true}]}`, ""},
		{AuthTypeLoginFlow, `{"request":{"url":"https://a.example.com/l"},"extract":{"from":"cookie","name":"sid"},"apply":{"as":"cookie","name":"sid"}}`,
			`{"request":{"method":"POST","url":"https://a.example.com/l","headers":[],"bodyType":"none","body":""},"extract":{"from":"cookie","name":"sid"},"apply":{"as":"cookie","name":"sid"},"scope":"once"}`},
		{AuthTypeLoginFlow, `{"request":{"url":"https://a.example.com/l"},"extract":{"from":"json","path":"$.t"},"apply":{"as":"bearer"},"scope":"forever"}`, ""},
		{AuthTypeCookieSession, `{}`, `{}`},
		{AuthType("kerberos"), `{}`, ""},
	}
	for _, tt := range tests {
		got, err := NormalizeAuthConfig(tt.typ, json.RawMessage(tt.config))
		if tt.want == "" {
			if err == nil {
				t.Errorf("%s %s: accepted as %s", tt.typ, tt.config, got)
			}
			continue
		}
		if err != nil || string(got) != tt.want {
			t.Errorf("%s %s:\n got %s, %v\nwant %s", tt.typ, tt.config, got, err, tt.want)
		}
	}
}

func TestValidateAuthSecrets(t *testing.T) {
	tests := []struct {
		name     string
		typ      AuthType
		changes  map[string]*string
		existing []string
		drop     []string
		wantErr  []string
	}{
		{name: "set required", typ: AuthTypeBearer, changes: map[string]*string{"token": ptr("t")}},
		{name: "keep existing", typ: AuthTypeBearer, existing: []string{"token"}},
		{name: "missing required", typ: AuthTypeBearer, wantErr: []string{"secrets.token"}},
		{name: "delete required", typ: AuthTypeBearer, changes: map[string]*string{"token": nil}, existing: []string{"token"}, wantErr: []string{"secrets.token"}},
		{name: "unknown key", typ: AuthTypeBasic, changes: map[string]*string{"password": ptr("p"), "token": ptr("t")}, wantErr: []string{"secrets.token"}},
		{name: "empty value", typ: AuthTypeBasic, changes: map[string]*string{"password": ptr("")}, wantErr: []string{"secrets.password"}},
		{name: "too long", typ: AuthTypeAPIKey, changes: map[string]*string{"value": ptr(strings.Repeat("x", MaxSecretValueBytes+1))}, wantErr: []string{"secrets.value"}},
		{name: "type change drops", typ: AuthTypeAPIKey, changes: map[string]*string{"value": ptr("v")}, existing: []string{"token"}, drop: []string{"token"}},
		{name: "optional secret", typ: AuthTypeOAuth2Password, changes: map[string]*string{"password": ptr("p")}},
		{name: "free-form names", typ: AuthTypeLoginFlow, changes: map[string]*string{"pin": ptr("1"), "otp_seed": ptr("2")}},
		{name: "free-form invalid name", typ: AuthTypeLoginFlow, changes: map[string]*string{"bad-name": ptr("1"), "9x": ptr("1")}, wantErr: []string{"secrets.9x", "secrets.bad-name"}},
		{name: "none has no secrets", typ: AuthTypeNone, changes: map[string]*string{"x": ptr("1")}, wantErr: []string{"secrets.x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			drop, err := ValidateAuthSecrets(tt.typ, tt.changes, tt.existing)
			if got := fieldsOf(err); !slices.Equal(got, tt.wantErr) {
				t.Fatalf("errors = %v, want %v", got, tt.wantErr)
			}
			if !slices.Equal(drop, tt.drop) {
				t.Errorf("drop = %v, want %v", drop, tt.drop)
			}
		})
	}
}

func TestEnvironmentInput(t *testing.T) {
	tests := []struct {
		name string
		in   EnvironmentInput
		want []string
	}{
		{"valid", EnvironmentInput{Name: "E", Variables: []VariableInput{{Key: "a", Value: ptr("1")}, {Key: "s", IsSecret: true}}}, nil},
		{"plain needs value", EnvironmentInput{Name: "E", Variables: []VariableInput{{Key: "a"}}}, []string{"variables[0].value"}},
		{"reserved and duplicate keys", EnvironmentInput{Name: "E", Variables: []VariableInput{{Key: "$uuid", Value: ptr("")}, {Key: "a", Value: ptr("")}, {Key: "a", Value: ptr("")}}}, []string{"variables[0].key", "variables[2].key"}},
		{"secret too long", EnvironmentInput{Name: "E", Variables: []VariableInput{{Key: "s", IsSecret: true, Value: ptr(strings.Repeat("x", MaxSecretValueBytes+1))}}}, []string{"variables[0].value"}},
		{"blank name", EnvironmentInput{Name: " "}, []string{"name"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fieldsOf(tt.in.Validate()); !slices.Equal(got, tt.want) {
				t.Errorf("fields = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDatasets(t *testing.T) {
	tests := []struct {
		name    string
		format  DatasetFormat
		data    string
		cols    []string
		rows    int
		wantErr bool
	}{
		{name: "csv with BOM and quotes", format: DatasetCSV, data: "\xEF\xBB\xBFemail, pass\na@x.test,\"p,1\"\nb@x.test,p2\n", cols: []string{"email", "pass"}, rows: 2},
		{name: "csv ragged", format: DatasetCSV, data: "a,b\n1,2,3\n", wantErr: true},
		{name: "csv header only", format: DatasetCSV, data: "a,b\n", wantErr: true},
		{name: "csv bad column", format: DatasetCSV, data: "a b\n1\n", wantErr: true},
		{name: "csv duplicate column", format: DatasetCSV, data: "a,a\n1,2\n", wantErr: true},
		{name: "csv not utf8", format: DatasetCSV, data: "a\n\xff\n", wantErr: true},
		{name: "json union of keys", format: DatasetJSON, data: `[{"b":1,"a":2},{"c":true,"a":3}]`, cols: []string{"a", "b", "c"}, rows: 2},
		{name: "json nested values allowed", format: DatasetJSON, data: `[{"u":{"n":1},"l":[1]}]`, cols: []string{"l", "u"}, rows: 1},
		{name: "json not array", format: DatasetJSON, data: `{"a":1}`, wantErr: true},
		{name: "json non-object row", format: DatasetJSON, data: `[{"a":1}, 2]`, wantErr: true},
		{name: "json trailing data", format: DatasetJSON, data: `[{"a":1}] [ ]`, wantErr: true},
		{name: "json empty array", format: DatasetJSON, data: `[]`, wantErr: true},
		{name: "json bad key", format: DatasetJSON, data: `[{"a.b":1}]`, wantErr: true},
		{name: "empty", format: DatasetCSV, data: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := ParseDataset(tt.format, []byte(tt.data))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if !slices.Equal(p.Columns, tt.cols) || p.Rows != tt.rows {
				t.Errorf("parsed = %+v", p)
			}
		})
	}

	prev, err := PreviewDataset(DatasetCSV, []byte("a,b\n1,2\n3,4\n5,6\n"), 2)
	if err != nil || len(prev.Rows) != 2 || prev.Rows[1]["b"] != "4" {
		t.Fatalf("csv preview = %+v, %v", prev, err)
	}
	prev, err = PreviewDataset(DatasetJSON, []byte(`[{"n":1.5},{"n":2},{"n":3}]`), 2)
	if err != nil || len(prev.Rows) != 2 || prev.Rows[0]["n"] != json.Number("1.5") {
		t.Fatalf("json preview = %+v, %v", prev, err)
	}

	for _, tc := range []struct {
		explicit, file, data string
		want                 DatasetFormat
	}{
		{"", "users.CSV", "[", DatasetCSV},
		{"", "x.json", "a,b", DatasetJSON},
		{"", "upload", "  [{}]", DatasetJSON},
		{"", "upload", "a,b", DatasetCSV},
		{"JSON", "x.csv", "", DatasetJSON},
	} {
		if got, _ := DetectDatasetFormat(tc.explicit, tc.file, []byte(tc.data)); got != tc.want {
			t.Errorf("DetectDatasetFormat(%q,%q) = %s, want %s", tc.explicit, tc.file, got, tc.want)
		}
	}
	if _, err := DetectDatasetFormat("xml", "", nil); err == nil {
		t.Error("xml format accepted")
	}
}

func TestNormalizeHost(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"API.Example.COM", "api.example.com"},
		{" api.example.com. ", "api.example.com"},
		{"bücher.example", "xn--bcher-kva.example"},
		{"203.0.113.7", "203.0.113.7"},
		{"[2001:db8::1]", "2001:db8::1"},
		{"::ffff:192.0.2.1", "192.0.2.1"},
		{"localhost", "localhost"},
		{"https://api.example.com", ""},
		{"api.example.com:443", ""},
		{"*.example.com", ""},
		{"api.example.com/x", ""},
		{"user@api.example.com", ""},
		{"intranet", ""},
		{"-bad-.example.com", ""},
		{"fe80::1%eth0", ""},
		{"", ""},
		{strings.Repeat("a", 64) + ".example.com", ""},
	}
	for _, tt := range tests {
		got, err := NormalizeHost(tt.in)
		if tt.want == "" {
			if err == nil {
				t.Errorf("NormalizeHost(%q) = %q, want error", tt.in, got)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("NormalizeHost(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}
}

func TestQuotaValidate(t *testing.T) {
	if err := (Quota{MaxVUs: 100, MaxDurationSec: 600, MaxConcurrentRuns: 1, MaxRunsPerDay: 50}).Validate(); err != nil {
		t.Fatal(err)
	}
	got := fieldsOf(Quota{}.Validate())
	if !slices.Equal(got, []string{"maxVus", "maxDurationSec", "maxConcurrentRuns", "maxRunsPerDay"}) {
		t.Fatalf("fields = %v", got)
	}
}

func ptr[T any](v T) *T { return &v }

func TestDatasetRowsAndSensitiveColumns(t *testing.T) {
	rows, p, err := DatasetRows(DatasetCSV, []byte("\xEF\xBB\xBFusername,password,city\nalice,pw1,Paris\nbob,pw2,Rome\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || p.Rows != 2 || rows[0]["username"] != "alice" || rows[1]["city"] != "Rome" {
		t.Errorf("csv rows = %v (%+v)", rows, p)
	}
	jrows, jp, err := DatasetRows(DatasetJSON, []byte(`[{"id":1,"token":"t1"},{"id":2,"token":"t2"}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(jrows) != 2 || jp.Columns[0] != "id" {
		t.Errorf("json rows = %v (%+v)", jrows, jp)
	}
	if _, _, err := DatasetRows("xml", []byte("x")); err == nil {
		t.Error("an unknown format must be rejected")
	}

	// Mirrors the engine's secretColumns (k6/engine/dataset.js): the same names must match.
	tests := []struct {
		columns []string
		want    []string
	}{
		{[]string{"id", "username", "password", "API_KEY", "sessionId", "token", "city", "client_secret", "Authorization"},
			[]string{"password", "API_KEY", "sessionId", "token", "client_secret", "Authorization"}},
		{[]string{"id", "name"}, nil},
		{nil, nil},
	}
	for _, tt := range tests {
		got := SensitiveColumns(tt.columns)
		if len(got) != len(tt.want) {
			t.Errorf("SensitiveColumns(%v) = %v, want %v", tt.columns, got, tt.want)
			continue
		}
		for i := range got {
			if got[i] != tt.want[i] {
				t.Errorf("SensitiveColumns(%v) = %v, want %v", tt.columns, got, tt.want)
			}
		}
	}
}
