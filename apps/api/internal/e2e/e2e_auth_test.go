package e2e

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// authStats mirrors the testbed's GET /_testbed/auth-stats.
type authStats struct {
	OAuth struct {
		TokenRequests      map[string]int
		TokensIssued       int
		ProtectedOK        int
		Protected401       int
		DistinctTokensSeen int
	}
	Login struct {
		LoginsByUser         map[string]int
		ProtectedByUser      map[string]int
		Logins               int
		LoginFailures        int
		ProtectedOK          int
		Protected401         int
		DistinctSessionsSeen int
	}
	Digest struct{ Challenges, OK int }
}

func (e *env) authStats() authStats {
	e.t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, e.testbed+"/_testbed/auth-stats", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var s authStats
	if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

// delta runs fn and returns how the testbed's auth counters changed.
func (e *env) delta(fn func()) authStats {
	e.t.Helper()
	before := e.authStats()
	fn()
	after := e.authStats()
	var d authStats
	d.OAuth.TokenRequests = map[string]int{}
	for g, n := range after.OAuth.TokenRequests {
		d.OAuth.TokenRequests[g] = n - before.OAuth.TokenRequests[g]
	}
	d.OAuth.TokensIssued = after.OAuth.TokensIssued - before.OAuth.TokensIssued
	d.OAuth.ProtectedOK = after.OAuth.ProtectedOK - before.OAuth.ProtectedOK
	d.OAuth.Protected401 = after.OAuth.Protected401 - before.OAuth.Protected401
	d.OAuth.DistinctTokensSeen = after.OAuth.DistinctTokensSeen - before.OAuth.DistinctTokensSeen
	d.Login.LoginsByUser, d.Login.ProtectedByUser = map[string]int{}, map[string]int{}
	for u, n := range after.Login.LoginsByUser {
		d.Login.LoginsByUser[u] = n - before.Login.LoginsByUser[u]
	}
	for u, n := range after.Login.ProtectedByUser {
		d.Login.ProtectedByUser[u] = n - before.Login.ProtectedByUser[u]
	}
	d.Login.Logins = after.Login.Logins - before.Login.Logins
	d.Login.LoginFailures = after.Login.LoginFailures - before.Login.LoginFailures
	d.Login.ProtectedOK = after.Login.ProtectedOK - before.Login.ProtectedOK
	d.Login.Protected401 = after.Login.Protected401 - before.Login.Protected401
	d.Login.DistinctSessionsSeen = after.Login.DistinctSessionsSeen - before.Login.DistinctSessionsSeen
	d.Digest.Challenges = after.Digest.Challenges - before.Digest.Challenges
	d.Digest.OK = after.Digest.OK - before.Digest.OK
	return d
}

func (e *env) profile(f fixture, body map[string]any) uint64 {
	e.t.Helper()
	var p domain.AuthProfile
	e.must(http.StatusCreated, "alice", http.MethodPost, f.ws+"/auth-profiles", body, &p)
	return p.ID
}

func (e *env) send(f fixture, reqID uint64) domain.DebugResult {
	e.t.Helper()
	var res domain.DebugResult
	e.must(http.StatusOK, "alice", http.MethodPost, fmt.Sprintf("%s/requests/%d/send", f.ws, reqID), map[string]any{"environmentId": f.envID}, &res)
	return res
}

func (e *env) runLoad(f fixture, reqID uint64, vus, seconds int, thresholds ...map[string]any) domain.Run {
	e.t.Helper()
	var run domain.Run
	e.must(http.StatusAccepted, "alice", http.MethodPost, f.ws+"/runs",
		map[string]any{"requestId": reqID, "environmentId": f.envID, "load": load(vus, seconds, thresholds...)}, &run)
	return e.waitRun(f.ws, run.ID, 120*time.Second)
}

// assertClean fails when any forbidden value, or its base64 / URL-escaped form, appears in v.
func assertClean(t *testing.T, v any, forbidden ...string) {
	t.Helper()
	b, _ := json.Marshal(v)
	text := string(b)
	for _, f := range forbidden {
		for _, form := range []string{f, base64.StdEncoding.EncodeToString([]byte(f)), url.QueryEscape(f)} {
			if form != "" && strings.Contains(text, form) {
				t.Errorf("output contains %q:\n%s", form, text)
			}
		}
	}
}

func requirePassed(t *testing.T, run domain.Run) {
	t.Helper()
	if run.Status != domain.RunPassed || run.Summary == nil || run.Summary.TotalRequests == 0 {
		t.Fatalf("run %s: status %s error %q summary %+v", run.ID, run.Status, run.Error, run.Summary)
	}
}

var (
	allOK        = map[string]any{"metric": "checks", "stat": "rate", "op": ">=", "value": 1}
	noFailures   = map[string]any{"metric": "http_req_failed", "stat": "rate", "op": "<", "value": 0.0001}
	okStatusOnly = []map[string]any{{"type": "status_in", "statuses": []int{200}}}
)

func oauthConfig(clientID, clientAuth string, extra map[string]any) map[string]any {
	c := map[string]any{"tokenUrl": "{{baseUrl}}/oauth/token", "clientId": clientID, "clientAuth": clientAuth}
	for k, v := range extra {
		c[k] = v
	}
	return c
}

func TestDigestAuth(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	digest := e.profile(f, map[string]any{"name": "Digest", "type": "digest",
		"config": map[string]any{"username": "testuser"}, "secrets": map[string]any{"password": "testpass"}})
	reqID := f.request("digest", "GET", "/auth/digest", digest, okStatusOnly)

	res := e.send(f, reqID)
	if res.Response == nil || res.Response.Status != 200 || !strings.Contains(res.Response.Body, `"scheme":"digest"`) {
		t.Fatalf("send = %+v error %q", res.Response, res.Error)
	}
	if res.Request == nil || strings.Contains(res.Request.URL, "@") {
		t.Errorf("the debug URL must not carry credentials: %+v", res.Request)
	}
	assertClean(t, res, "testpass")

	var run domain.Run
	d := e.delta(func() { run = e.runLoad(f, reqID, 2, 3, allOK, noFailures) })
	requirePassed(t, run)
	if run.Summary.FailedRequests != 0 || d.Digest.OK == 0 {
		t.Errorf("failed %d, digest ok %d", run.Summary.FailedRequests, d.Digest.OK)
	}
}

func TestOAuth2ClientCredentials(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	const secret = "testbed-client-secret"

	for _, clientAuth := range []string{"body", "basic"} {
		t.Run("client auth "+clientAuth, func(t *testing.T) {
			p := e.profile(f, map[string]any{"name": "OAuth " + clientAuth, "type": "oauth2_client_credentials",
				"config": oauthConfig("testbed-client", clientAuth, map[string]any{"scope": "read"}), "secrets": map[string]any{"clientSecret": secret}})
			reqID := f.request("oauth "+clientAuth, "GET", "/oauth/protected", p, []map[string]any{
				{"type": "status_in", "statuses": []int{200}}, {"type": "jsonpath_equals", "path": "$.scope", "equals": "read"},
			})

			res := e.send(f, reqID)
			if res.Response == nil || res.Response.Status != 200 {
				t.Fatalf("send = %+v error %q", res.Response, res.Error)
			}
			if len(res.Auth) != 1 || !res.Auth[0].OK || res.Auth[0].Step != "oauth2 client_credentials" || res.Auth[0].ExpiresInSec != 3600 {
				t.Errorf("auth steps = %+v", res.Auth)
			}
			// The access token only exists at run time: the engine must have masked it.
			assertClean(t, res, "tb_", secret, "testbed-client:"+secret)
			if auth := res.Request.Headers["Authorization"]; len(auth) != 1 || auth[0] != "Bearer ***" {
				t.Errorf("Authorization header = %v", auth)
			}

			var run domain.Run
			d := e.delta(func() { run = e.runLoad(f, reqID, 3, 4, allOK, noFailures) })
			requirePassed(t, run)
			// One token is fetched in setup and shared by all VUs.
			if d.OAuth.TokenRequests["client_credentials"] != 1 || d.OAuth.ProtectedOK == 0 || run.Summary.FailedRequests != 0 {
				t.Errorf("token requests %v, protected ok %d, failed %d", d.OAuth.TokenRequests, d.OAuth.ProtectedOK, run.Summary.FailedRequests)
			}
		})
	}
}

// TestTokenExpiresMidRun is the phase's acceptance test: tokens live 3 s, the
// run lasts 10 s, and every request still succeeds because VUs refresh in time.
func TestTokenExpiresMidRun(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()

	t.Run("client credentials", func(t *testing.T) {
		p := e.profile(f, map[string]any{"name": "Short CC", "type": "oauth2_client_credentials",
			"config": oauthConfig("testbed-short", "body", nil), "secrets": map[string]any{"clientSecret": "testbed-short-secret"}})
		reqID := f.request("short cc", "GET", "/oauth/protected", p, okStatusOnly)
		var run domain.Run
		d := e.delta(func() { run = e.runLoad(f, reqID, 3, 10, allOK, noFailures) })
		requirePassed(t, run)
		if run.Summary.FailedRequests != 0 || run.Summary.StatusCodes["200"] != run.Summary.TotalRequests {
			t.Errorf("failed %d, status codes %v", run.Summary.FailedRequests, run.Summary.StatusCodes)
		}
		// 10 s with 3 s tokens: several distinct tokens must have been used, and none rejected.
		if d.OAuth.DistinctTokensSeen < 3 || d.OAuth.Protected401 != 0 {
			t.Errorf("distinct tokens %d, 401s %d (token requests %v)", d.OAuth.DistinctTokensSeen, d.OAuth.Protected401, d.OAuth.TokenRequests)
		}
	})

	t.Run("password grant refreshes with the refresh token, falling back to the password", func(t *testing.T) {
		p := e.profile(f, map[string]any{"name": "Short PW", "type": "oauth2_password",
			"config":  oauthConfig("testbed-short", "basic", map[string]any{"username": "testuser"}),
			"secrets": map[string]any{"password": "testpass", "clientSecret": "testbed-short-secret"}})
		reqID := f.request("short pw", "GET", "/oauth/protected", p, okStatusOnly)
		var run domain.Run
		d := e.delta(func() { run = e.runLoad(f, reqID, 3, 10, allOK, noFailures) })
		requirePassed(t, run)
		if run.Summary.FailedRequests != 0 || d.OAuth.Protected401 != 0 {
			t.Errorf("failed %d, 401s %d", run.Summary.FailedRequests, d.OAuth.Protected401)
		}
		if d.OAuth.TokenRequests["refresh_token"] == 0 || d.OAuth.DistinctTokensSeen < 3 {
			t.Errorf("refresh grants %d, distinct tokens %d (requests %v)", d.OAuth.TokenRequests["refresh_token"], d.OAuth.DistinctTokensSeen, d.OAuth.TokenRequests)
		}
	})
}

// A server that reports a long lifetime but invalidates tokens early: the
// engine logs in again after the 401 and retries once, without counting the
// first 401 as a failed request.
func TestRetryAfter401(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	p := e.profile(f, map[string]any{"name": "Lying", "type": "oauth2_client_credentials",
		"config": oauthConfig("testbed-lying", "body", nil), "secrets": map[string]any{"clientSecret": "testbed-lying-secret"}})
	reqID := f.request("lying", "GET", "/oauth/protected", p, okStatusOnly)
	var run domain.Run
	d := e.delta(func() { run = e.runLoad(f, reqID, 2, 8, allOK, noFailures) })
	requirePassed(t, run)
	if d.OAuth.Protected401 == 0 || d.OAuth.TokensIssued < 3 {
		t.Errorf("the 401 path was not exercised: 401s %d, tokens issued %d", d.OAuth.Protected401, d.OAuth.TokensIssued)
	}
	if run.Summary.FailedRequests != 0 {
		t.Errorf("tolerated 401s counted as failures: %d", run.Summary.FailedRequests)
	}
}

func TestLoginFlowVariants(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	body := `{"username":"{{$auth.user}}","password":"{{$auth.pass}}"}`
	login := func(variant string) map[string]any {
		return map[string]any{"method": "POST", "url": "{{baseUrl}}/login?variant=" + variant, "headers": []map[string]any{},
			"bodyType": "json", "body": body}
	}
	tests := []struct {
		name       string
		variant    string
		extract    map[string]any
		apply      map[string]any
		scope      string
		wantLogins func(vus int) int
		via        string
	}{
		{"json token once as bearer", "json", map[string]any{"from": "json", "path": "$.token"}, map[string]any{"as": "bearer"}, "once", func(int) int { return 1 }, "bearer"},
		{"header token per VU as custom header", "header", map[string]any{"from": "header", "name": "X-Auth-Token"}, map[string]any{"as": "header", "name": "X-Auth-Token"}, "per-vu", func(vus int) int { return vus }, "header"},
		{"cookie token once as cookie", "cookie", map[string]any{"from": "cookie", "name": "session"}, map[string]any{"as": "cookie", "name": "session"}, "once", func(int) int { return 1 }, "cookie"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := e.profile(f, map[string]any{"name": "Login " + tt.name, "type": "login_flow",
				"config":  map[string]any{"request": login(tt.variant), "extract": tt.extract, "apply": tt.apply, "scope": tt.scope},
				"secrets": map[string]any{"user": "testuser", "pass": "testpass"}})
			reqID := f.request("session "+tt.name, "GET", "/session/protected", p, []map[string]any{
				{"type": "status_in", "statuses": []int{200}}, {"type": "jsonpath_equals", "path": "$.via", "equals": tt.via},
			})

			res := e.send(f, reqID)
			if res.Response == nil || res.Response.Status != 200 || res.Error != "" {
				t.Fatalf("send = %+v error %q", res.Response, res.Error)
			}
			if len(res.Auth) != 1 || res.Auth[0].Step != "login" || !res.Auth[0].OK {
				t.Errorf("auth steps = %+v", res.Auth)
			}
			assertClean(t, res, "testpass", "sess_")

			const vus = 3
			var run domain.Run
			d := e.delta(func() { run = e.runLoad(f, reqID, vus, 4, allOK, noFailures) })
			requirePassed(t, run)
			if d.Login.Logins != tt.wantLogins(vus) || run.Summary.FailedRequests != 0 {
				t.Errorf("logins %d (want %d), failed %d", d.Login.Logins, tt.wantLogins(vus), run.Summary.FailedRequests)
			}
			if d.Login.ProtectedOK == 0 || d.Login.Protected401 != 0 {
				t.Errorf("protected ok %d, 401s %d", d.Login.ProtectedOK, d.Login.Protected401)
			}
		})
	}

	t.Run("a ttl shorter than the session logs in again before it expires", func(t *testing.T) {
		cfg := map[string]any{"request": login("json"), "extract": map[string]any{"from": "json", "path": "$.token"},
			"apply": map[string]any{"as": "bearer"}, "scope": "once", "ttlSeconds": 2}
		cfg["request"].(map[string]any)["url"] = "{{baseUrl}}/login?variant=json&ttl=3"
		p := e.profile(f, map[string]any{"name": "Login ttl", "type": "login_flow", "config": cfg,
			"secrets": map[string]any{"user": "testuser", "pass": "testpass"}})
		reqID := f.request("session ttl", "GET", "/session/protected", p, okStatusOnly)
		var run domain.Run
		d := e.delta(func() { run = e.runLoad(f, reqID, 2, 8, allOK, noFailures) })
		requirePassed(t, run)
		if d.Login.Logins < 3 || d.Login.Protected401 != 0 || run.Summary.FailedRequests != 0 {
			t.Errorf("logins %d, 401s %d, failed %d", d.Login.Logins, d.Login.Protected401, run.Summary.FailedRequests)
		}
	})

	t.Run("wrong credentials fail the run at setup with a clear error", func(t *testing.T) {
		p := e.profile(f, map[string]any{"name": "Login bad", "type": "login_flow",
			"config": map[string]any{"request": login("json"), "extract": map[string]any{"from": "json", "path": "$.token"},
				"apply": map[string]any{"as": "bearer"}, "scope": "once"},
			"secrets": map[string]any{"user": "testuser", "pass": "wrong-pass-123"}})
		reqID := f.request("session bad", "GET", "/session/protected", p, okStatusOnly)
		run := e.runLoad(f, reqID, 2, 3)
		if run.Status != domain.RunError || !strings.Contains(run.Error, "login answered HTTP 401") {
			t.Fatalf("status %s error %q", run.Status, run.Error)
		}
		assertClean(t, run, "wrong-pass-123")
	})
}

func TestCookieSession(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	p := e.profile(f, map[string]any{"name": "Cookie session", "type": "cookie_session",
		"config": map[string]any{"login": map[string]any{"method": "POST", "url": "{{baseUrl}}/login?variant=cookie", "headers": []map[string]any{},
			"bodyType": "json", "body": `{"username":"{{$auth.user}}","password":"{{$auth.pass}}"}`}},
		"secrets": map[string]any{"user": "testuser", "pass": "testpass"}})
	reqID := f.request("cookie session", "GET", "/session/protected", p, []map[string]any{
		{"type": "status_in", "statuses": []int{200}}, {"type": "jsonpath_equals", "path": "$.via", "equals": "cookie"},
	})
	res := e.send(f, reqID)
	if res.Response == nil || res.Response.Status != 200 || res.Error != "" {
		t.Fatalf("send = %+v error %q", res.Response, res.Error)
	}
	assertClean(t, res, "testpass", "sess_")

	var run domain.Run
	d := e.delta(func() { run = e.runLoad(f, reqID, 3, 4, allOK, noFailures) })
	requirePassed(t, run)
	// The cookie jar lives per VU: one login each, then every request carries the session.
	if d.Login.Logins != 3 || d.Login.DistinctSessionsSeen != 3 || run.Summary.FailedRequests != 0 {
		t.Errorf("logins %d, sessions %d, failed %d", d.Login.Logins, d.Login.DistinctSessionsSeen, run.Summary.FailedRequests)
	}
}

// A folder's auth profile is inherited by requests that say "inherit".
func TestFolderAuthInheritance(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	p := e.profile(f, map[string]any{"name": "Folder OAuth", "type": "oauth2_client_credentials",
		"config": oauthConfig("testbed-client", "body", nil), "secrets": map[string]any{"clientSecret": "testbed-client-secret"}})
	var folder, child domain.Collection
	e.must(http.StatusCreated, "alice", http.MethodPost, f.ws+"/collections", map[string]any{"name": "Secured", "authProfileId": p}, &folder)
	e.must(http.StatusCreated, "alice", http.MethodPost, f.ws+"/collections", map[string]any{"name": "Nested", "parentId": folder.ID}, &child)
	var req domain.Request
	e.must(http.StatusCreated, "alice", http.MethodPost, f.ws+"/requests", map[string]any{
		"collectionId": child.ID, "name": "inherits", "method": "GET", "url": "{{baseUrl}}/oauth/protected", "authMode": "inherit",
		"checks": okStatusOnly,
	}, &req)
	res := e.send(f, req.ID)
	if res.Response == nil || res.Response.Status != 200 || len(res.Auth) != 1 {
		t.Fatalf("inherited auth not applied: %+v steps %+v error %q", res.Response, res.Auth, res.Error)
	}
	requirePassed(t, e.runLoad(f, req.ID, 2, 3, allOK, noFailures))

	// "No auth" on the request overrides the folder.
	e.must(http.StatusOK, "alice", http.MethodPut, fmt.Sprintf("%s/requests/%d", f.ws, req.ID), map[string]any{
		"name": "inherits", "method": "GET", "url": "{{baseUrl}}/oauth/protected", "authMode": "none", "checks": []any{},
	}, nil)
	if res := e.send(f, req.ID); res.Response == nil || res.Response.Status != 401 || len(res.Auth) != 0 {
		t.Errorf("authMode none must override the folder: %+v steps %+v", res.Response, res.Auth)
	}
}

func TestAuthTestEndpoint(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	const secret = "testbed-client-secret"
	good := e.profile(f, map[string]any{"name": "Good", "type": "oauth2_client_credentials",
		"config": oauthConfig("testbed-client", "body", nil), "secrets": map[string]any{"clientSecret": secret}})
	bad := e.profile(f, map[string]any{"name": "Bad", "type": "oauth2_client_credentials",
		"config": oauthConfig("testbed-client", "body", nil), "secrets": map[string]any{"clientSecret": "not-the-secret-1"}})
	cookie := e.profile(f, map[string]any{"name": "Cookie", "type": "cookie_session",
		"config": map[string]any{"login": map[string]any{"method": "POST", "url": "{{baseUrl}}/login?variant=cookie", "headers": []map[string]any{},
			"bodyType": "json", "body": `{"username":"testuser","password":"{{$auth.pass}}"}`}},
		"secrets": map[string]any{"pass": "testpass"}})
	test := func(id uint64) domain.DebugResult {
		var res domain.DebugResult
		e.must(http.StatusOK, "alice", http.MethodPost, fmt.Sprintf("%s/auth-profiles/%d/test", f.ws, id), map[string]any{"environmentId": f.envID}, &res)
		return res
	}

	t.Run("shows the token exchange with the credential masked", func(t *testing.T) {
		res := test(good)
		if res.Error != "" || res.Response == nil || res.Response.Status != 200 {
			t.Fatalf("result = %+v error %q", res.Response, res.Error)
		}
		if !strings.Contains(res.Response.Body, `"access_token":"***"`) || !strings.Contains(res.Response.Body, `"expires_in":3600`) {
			t.Errorf("body = %s", res.Response.Body)
		}
		if len(res.Auth) != 1 || !res.Auth[0].OK || res.Auth[0].Status != 200 {
			t.Errorf("auth steps = %+v", res.Auth)
		}
		assertClean(t, res, "tb_", secret)
	})

	t.Run("reports why it failed", func(t *testing.T) {
		res := test(bad)
		if !strings.Contains(res.Error, "invalid_client") || len(res.Auth) != 1 || res.Auth[0].OK {
			t.Errorf("error %q steps %+v", res.Error, res.Auth)
		}
		assertClean(t, res, "not-the-secret-1")
	})

	t.Run("masks cookies set by a login", func(t *testing.T) {
		res := test(cookie)
		if res.Error != "" || res.Response == nil || res.Response.Status != 200 {
			t.Fatalf("result = %+v error %q", res.Response, res.Error)
		}
		assertClean(t, res, "testpass", "sess_")
		var set []string
		for k, v := range res.Response.Headers {
			if strings.EqualFold(k, "Set-Cookie") {
				set = v
			}
		}
		if len(set) != 1 || !strings.HasPrefix(set[0], "session=***") {
			t.Errorf("Set-Cookie = %v", set)
		}
	})

	t.Run("static credentials have nothing to acquire", func(t *testing.T) {
		e.must(http.StatusBadRequest, "alice", http.MethodPost, fmt.Sprintf("%s/auth-profiles/%d/test", f.ws, f.bearer), nil, nil)
	})

	t.Run("is audited and needs the editor role", func(t *testing.T) {
		e.must(http.StatusNotFound, "mallory", http.MethodPost, fmt.Sprintf("%s/auth-profiles/%d/test", f.ws, good), nil, nil)
		var page struct{ Items []domain.AuditEntry }
		e.must(http.StatusOK, "alice", http.MethodGet, f.ws+"/audit-logs", nil, &page)
		found := false
		for _, a := range page.Items {
			found = found || a.Action == "auth_profile.test"
		}
		if !found {
			t.Errorf("no auth_profile.test audit entry in %+v", page.Items)
		}
		assertClean(t, page, secret)
	})
}

// Token and login URLs are targets: the guard applies to them, not only to the request URL.
func TestGuardBlocksPrivateAuthURLs(t *testing.T) {
	e := setup(t, options{allowPrivate: false})
	f := e.fixture()
	p := e.profile(f, map[string]any{"name": "Metadata", "type": "oauth2_client_credentials",
		"config":  map[string]any{"tokenUrl": "http://169.254.169.254/oauth/token", "clientId": "x", "clientAuth": "body"},
		"secrets": map[string]any{"clientSecret": "irrelevant-secret"}})
	reqID := f.request("blocked", "GET", "/oauth/protected", p, nil)

	check := func(name string, r resp) {
		t.Helper()
		var env struct {
			Error struct{ Code, Message string }
		}
		_ = json.Unmarshal(r.body, &env)
		if r.code != http.StatusForbidden || env.Error.Code != "target_blocked" ||
			!strings.Contains(env.Error.Message, `auth profile "Metadata"`) || !strings.Contains(env.Error.Message, "169.254.169.254") {
			t.Errorf("%s = %d %s", name, r.code, r.body)
		}
	}
	check("run", e.do("alice", http.MethodPost, f.ws+"/runs", map[string]any{"requestId": reqID, "environmentId": f.envID, "load": load(1, 1)}))
	check("send", e.do("alice", http.MethodPost, fmt.Sprintf("%s/requests/%d/send", f.ws, reqID), map[string]any{"environmentId": f.envID}))
	check("test auth", e.do("alice", http.MethodPost, fmt.Sprintf("%s/auth-profiles/%d/test", f.ws, p), map[string]any{"environmentId": f.envID}))
}
