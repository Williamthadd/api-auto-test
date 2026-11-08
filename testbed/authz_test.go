package main

import (
	"crypto/md5" //nolint:gosec // HTTP Digest requires MD5
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func form(kv ...string) string {
	v := url.Values{}
	for i := 0; i < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return v.Encode()
}

var formHeader = map[string]string{"Content-Type": "application/x-www-form-urlencoded"}

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return v
}

func md5s(s string) string {
	sum := md5.Sum([]byte(s)) //nolint:gosec // test
	return hex.EncodeToString(sum[:])
}

// digestHeader answers a challenge exactly as RFC 7616 describes, independently of the server code.
func digestHeader(challenge, method, uri, user, pass string) string {
	p := parseDigestParams(strings.TrimPrefix(challenge, "Digest "))
	nc, cnonce := "00000001", "0a4f113b"
	ha1 := md5s(user + ":" + p["realm"] + ":" + pass)
	ha2 := md5s(method + ":" + uri)
	resp := md5s(strings.Join([]string{ha1, p["nonce"], nc, cnonce, "auth", ha2}, ":"))
	return fmt.Sprintf(`Digest username=%q, realm=%q, nonce=%q, uri=%q, algorithm=MD5, response=%q, qop=auth, nc=%s, cnonce=%q, opaque=%q`,
		user, p["realm"], p["nonce"], uri, resp, nc, cnonce, p["opaque"])
}

func TestDigest(t *testing.T) {
	srv := newTestServer(t)
	res, _ := call(t, srv, "GET", "/auth/digest?x=1", "", nil)
	if res.StatusCode != 401 || !strings.HasPrefix(res.Header.Get("WWW-Authenticate"), "Digest realm=") {
		t.Fatalf("no challenge: %d %q", res.StatusCode, res.Header.Get("WWW-Authenticate"))
	}
	challenge := res.Header.Get("WWW-Authenticate")

	tests := []struct {
		name       string
		method     string
		authHeader string
		want       int
	}{
		{"correct response", "GET", digestHeader(challenge, "GET", "/auth/digest?x=1", BasicUser, BasicPass), 200},
		{"wrong password", "GET", digestHeader(challenge, "GET", "/auth/digest?x=1", BasicUser, "nope"), 401},
		{"wrong user", "GET", digestHeader(challenge, "GET", "/auth/digest?x=1", "mallory", BasicPass), 401},
		{"response computed for another uri", "GET", digestHeader(challenge, "GET", "/auth/other", BasicUser, BasicPass), 401},
		{"forged nonce", "GET", strings.Replace(digestHeader(challenge, "GET", "/auth/digest?x=1", BasicUser, BasicPass), "nonce=\"", "nonce=\"1", 1), 401},
		{"basic credentials are not digest", "GET", "Basic dGVzdHVzZXI6dGVzdHBhc3M=", 401},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, _ := call(t, srv, tt.method, "/auth/digest?x=1", "", map[string]string{"Authorization": tt.authHeader})
			if res.StatusCode != tt.want {
				t.Errorf("status = %d, want %d", res.StatusCode, tt.want)
			}
		})
	}
}

func TestOAuthToken(t *testing.T) {
	srv := newTestServer(t)
	type tokenResp struct {
		AccessToken  string `json:"access_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int    `json:"expires_in"`
		RefreshToken string `json:"refresh_token"`
		Scope        string `json:"scope"`
		Error        string `json:"error"`
	}
	basic := func(id, secret string) map[string]string {
		h := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
		req, _ := http.NewRequest("GET", "/", nil)
		req.SetBasicAuth(id, secret)
		h["Authorization"] = req.Header.Get("Authorization")
		return h
	}

	t.Run("client credentials with credentials in the body", func(t *testing.T) {
		res, body := call(t, srv, "POST", "/oauth/token", form("grant_type", "client_credentials", "client_id", OAuthClientID, "client_secret", OAuthClientSecret, "scope", "read"), formHeader)
		tr := decode[tokenResp](t, body)
		if res.StatusCode != 200 || tr.TokenType != "Bearer" || tr.ExpiresIn != 3600 || tr.AccessToken == "" || tr.Scope != "read" || tr.RefreshToken != "" {
			t.Fatalf("%d %s", res.StatusCode, body)
		}
		res, _ = call(t, srv, "GET", "/oauth/protected", "", map[string]string{"Authorization": "Bearer " + tr.AccessToken})
		if res.StatusCode != 200 {
			t.Errorf("protected with fresh token = %d", res.StatusCode)
		}
	})

	t.Run("client credentials with HTTP Basic client auth", func(t *testing.T) {
		res, _ := call(t, srv, "POST", "/oauth/token", form("grant_type", "client_credentials"), basic(OAuthClientID, OAuthClientSecret))
		if res.StatusCode != 200 {
			t.Errorf("status = %d", res.StatusCode)
		}
	})

	t.Run("password grant issues a rotating refresh token", func(t *testing.T) {
		_, body := call(t, srv, "POST", "/oauth/token", form("grant_type", "password", "username", BasicUser, "password", BasicPass, "client_id", OAuthClientID, "client_secret", OAuthClientSecret), formHeader)
		first := decode[tokenResp](t, body)
		if first.RefreshToken == "" {
			t.Fatalf("no refresh token: %s", body)
		}
		refresh := func(rt string) (int, tokenResp) {
			res, body := call(t, srv, "POST", "/oauth/token", form("grant_type", "refresh_token", "refresh_token", rt, "client_id", OAuthClientID, "client_secret", OAuthClientSecret), formHeader)
			return res.StatusCode, decode[tokenResp](t, body)
		}
		code, second := refresh(first.RefreshToken)
		if code != 200 || second.AccessToken == "" || second.AccessToken == first.AccessToken || second.RefreshToken == first.RefreshToken {
			t.Fatalf("refresh = %d %+v", code, second)
		}
		if code, _ := refresh(first.RefreshToken); code != 400 {
			t.Errorf("a used refresh token must not work twice, got %d", code)
		}
	})

	t.Run("rejections", func(t *testing.T) {
		for name, tc := range map[string]struct {
			body string
			want int
		}{
			"wrong secret":       {form("grant_type", "client_credentials", "client_id", OAuthClientID, "client_secret", "x"), 401},
			"unknown client":     {form("grant_type", "client_credentials", "client_id", "nobody", "client_secret", "x"), 401},
			"bad user password":  {form("grant_type", "password", "username", BasicUser, "password", "x", "client_id", OAuthClientID, "client_secret", OAuthClientSecret), 400},
			"unsupported grant":  {form("grant_type", "implicit", "client_id", OAuthClientID, "client_secret", OAuthClientSecret), 400},
			"secret is required": {form("grant_type", "client_credentials", "client_id", OAuthClientID), 401},
		} {
			res, _ := call(t, srv, "POST", "/oauth/token", tc.body, formHeader)
			if res.StatusCode != tc.want {
				t.Errorf("%s: status = %d, want %d", name, res.StatusCode, tc.want)
			}
		}
	})

	t.Run("short-lived tokens expire and the protected resource says so", func(t *testing.T) {
		_, body := call(t, srv, "POST", "/oauth/token", form("grant_type", "client_credentials", "client_id", OAuthShortClientID, "client_secret", OAuthShortClientSecret), formHeader)
		tr := decode[tokenResp](t, body)
		if tr.ExpiresIn != 3 {
			t.Fatalf("expires_in = %d", tr.ExpiresIn)
		}
		hdr := map[string]string{"Authorization": "Bearer " + tr.AccessToken}
		if res, _ := call(t, srv, "GET", "/oauth/protected", "", hdr); res.StatusCode != 200 {
			t.Fatalf("fresh = %d", res.StatusCode)
		}
		time.Sleep(3200 * time.Millisecond)
		res, body := call(t, srv, "GET", "/oauth/protected", "", hdr)
		if res.StatusCode != 401 || !strings.Contains(body, "token_expired") {
			t.Errorf("expired = %d %s", res.StatusCode, body)
		}
	})

	t.Run("the lying client reports a long lifetime for short-lived tokens", func(t *testing.T) {
		_, body := call(t, srv, "POST", "/oauth/token", form("grant_type", "client_credentials", "client_id", OAuthLyingClientID, "client_secret", OAuthLyingClientSecret), formHeader)
		tr := decode[tokenResp](t, body)
		if tr.ExpiresIn != 3600 {
			t.Fatalf("expires_in = %d", tr.ExpiresIn)
		}
		time.Sleep(2200 * time.Millisecond)
		if res, _ := call(t, srv, "GET", "/oauth/protected", "", map[string]string{"Authorization": "Bearer " + tr.AccessToken}); res.StatusCode != 401 {
			t.Errorf("status = %d, want 401", res.StatusCode)
		}
	})

	t.Run("protected resource rejects missing and unknown tokens", func(t *testing.T) {
		for _, h := range []map[string]string{nil, {"Authorization": "Bearer nope"}, {"Authorization": "Basic x"}} {
			if res, _ := call(t, srv, "GET", "/oauth/protected", "", h); res.StatusCode != 401 {
				t.Errorf("%v: status = %d", h, res.StatusCode)
			}
		}
	})
}

func TestLoginAndSessions(t *testing.T) {
	srv := newTestServer(t)
	jsonHeader := map[string]string{"Content-Type": "application/json"}
	creds := fmt.Sprintf(`{"username":%q,"password":%q}`, BasicUser, BasicPass)

	t.Run("token in the JSON body", func(t *testing.T) {
		res, body := call(t, srv, "POST", "/login", creds, jsonHeader)
		out := decode[struct {
			Token     string
			ExpiresIn int
		}](t, body)
		if res.StatusCode != 200 || out.Token == "" || out.ExpiresIn != 3600 {
			t.Fatalf("%d %s", res.StatusCode, body)
		}
		for name, hdr := range map[string]map[string]string{
			"bearer": {"Authorization": "Bearer " + out.Token},
			"header": {"X-Auth-Token": out.Token},
			"cookie": {"Cookie": "session=" + out.Token},
		} {
			res, body := call(t, srv, "GET", "/session/protected", "", hdr)
			if res.StatusCode != 200 || !strings.Contains(body, `"via":"`+name+`"`) {
				t.Errorf("via %s: %d %s", name, res.StatusCode, body)
			}
		}
	})

	t.Run("token in a header", func(t *testing.T) {
		res, _ := call(t, srv, "POST", "/login?variant=header", creds, jsonHeader)
		if res.StatusCode != 200 || res.Header.Get("X-Auth-Token") == "" {
			t.Fatalf("%d %v", res.StatusCode, res.Header)
		}
	})

	t.Run("token in a cookie, form login", func(t *testing.T) {
		res, _ := call(t, srv, "POST", "/login?variant=cookie", form("username", BasicUser, "password", BasicPass), formHeader)
		cookie := res.Header.Get("Set-Cookie")
		if res.StatusCode != 200 || !strings.HasPrefix(cookie, "session=sess_") || !strings.Contains(cookie, "HttpOnly") {
			t.Fatalf("%d %q", res.StatusCode, cookie)
		}
	})

	t.Run("bad credentials", func(t *testing.T) {
		res, _ := call(t, srv, "POST", "/login", `{"username":"testuser","password":"x"}`, jsonHeader)
		if res.StatusCode != 401 {
			t.Errorf("status = %d", res.StatusCode)
		}
		if res, _ := call(t, srv, "POST", "/login", `not json`, jsonHeader); res.StatusCode != 400 {
			t.Errorf("malformed body status = %d", res.StatusCode)
		}
	})

	t.Run("sessions expire after ttl", func(t *testing.T) {
		_, body := call(t, srv, "POST", "/login?ttl=1", creds, jsonHeader)
		tok := decode[struct{ Token string }](t, body).Token
		hdr := map[string]string{"Authorization": "Bearer " + tok}
		if res, _ := call(t, srv, "GET", "/session/protected", "", hdr); res.StatusCode != 200 {
			t.Fatal("fresh session rejected")
		}
		time.Sleep(1200 * time.Millisecond)
		if res, _ := call(t, srv, "GET", "/session/protected", "", hdr); res.StatusCode != 401 {
			t.Errorf("expired session status = %d", res.StatusCode)
		}
	})

	t.Run("anonymous access is rejected", func(t *testing.T) {
		if res, _ := call(t, srv, "GET", "/session/protected", "", nil); res.StatusCode != 401 {
			t.Errorf("status = %d", res.StatusCode)
		}
	})
}

func TestAuthStatsAndReset(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/oauth/token", form("grant_type", "client_credentials", "client_id", OAuthClientID, "client_secret", OAuthClientSecret), formHeader)
	_, body := call(t, srv, "GET", "/_testbed/auth-stats", "", nil)
	stats := decode[struct {
		OAuth struct {
			TokenRequests map[string]int
			TokensIssued  int
		}
	}](t, body)
	if stats.OAuth.TokensIssued != 1 || stats.OAuth.TokenRequests["client_credentials"] != 1 {
		t.Fatalf("stats = %s", body)
	}
	call(t, srv, "POST", "/_testbed/reset", "", nil)
	_, body = call(t, srv, "GET", "/_testbed/auth-stats", "", nil)
	if stats := decode[struct{ OAuth struct{ TokensIssued int } }](t, body); stats.OAuth.TokensIssued != 0 {
		t.Errorf("reset did not clear auth stats: %s", body)
	}
}

func TestPerUserAccountsAndCounters(t *testing.T) {
	srv := newTestServer(t)
	jsonHeader := map[string]string{"Content-Type": "application/json"}
	for _, u := range []struct{ user, pass string }{{"alice", "alice-pw-1"}, {"bob", "bob-pw-2"}} {
		_, body := call(t, srv, "POST", "/login", fmt.Sprintf(`{"username":%q,"password":%q}`, u.user, u.pass), jsonHeader)
		tok := decode[struct{ Token string }](t, body).Token
		if tok == "" {
			t.Fatalf("%s could not log in: %s", u.user, body)
		}
		for range 2 {
			_, who := call(t, srv, "GET", "/session/protected", "", map[string]string{"Authorization": "Bearer " + tok})
			if !strings.Contains(who, `"user":"`+u.user+`"`) {
				t.Errorf("session of %s reports %s", u.user, who)
			}
		}
	}
	// A password that belongs to another account is not accepted.
	if res, _ := call(t, srv, "POST", "/login", `{"username":"alice","password":"bob-pw-2"}`, jsonHeader); res.StatusCode != 401 {
		t.Errorf("cross-account password accepted: %d", res.StatusCode)
	}
	_, body := call(t, srv, "GET", "/_testbed/auth-stats", "", nil)
	stats := decode[struct {
		Login struct {
			LoginsByUser    map[string]int
			ProtectedByUser map[string]int
			LoginFailures   int
		}
	}](t, body)
	if stats.Login.LoginsByUser["alice"] != 1 || stats.Login.LoginsByUser["bob"] != 1 ||
		stats.Login.ProtectedByUser["alice"] != 2 || stats.Login.ProtectedByUser["bob"] != 2 || stats.Login.LoginFailures != 1 {
		t.Errorf("stats = %s", body)
	}
}
