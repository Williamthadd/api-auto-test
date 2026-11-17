package e2e

import (
	"testing"
)

// Auto-Auth: a request uses an OAuth2 password-grant client like a Keycloak public client (no
// client secret, extra form parameters). Each send logs in, puts the access token in the
// Authorization header, and nothing secret reaches the output.
func TestAutoAuthPublicClientWithExtraParams(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	client := e.profile(f, map[string]any{"name": "Auto-Auth testbed", "type": "oauth2_password",
		"config": oauthConfig("testbed-client", "body", map[string]any{
			"username": "testuser",
			"extraParams": []map[string]any{
				{"key": "realm", "value": "{{baseUrl}}", "enabled": true},
				{"key": "unused", "value": "x", "enabled": false},
			},
		}),
		"secrets": map[string]any{"password": "testpass"}})

	reqID := f.request("auto-auth protected", "GET", "/oauth/protected", client, okStatusOnly)
	res := e.send(f, reqID)
	if res.Response == nil || res.Response.Status != 200 {
		t.Fatalf("send = %+v error %q auth %+v", res.Response, res.Error, res.Auth)
	}
	if auth := res.Request.Headers["Authorization"]; len(auth) != 1 || auth[0] != "Bearer ***" {
		t.Errorf("Authorization header = %v, want the masked bearer token", auth)
	}
	if len(res.Auth) == 0 || !res.Auth[0].OK {
		t.Errorf("auth steps = %+v", res.Auth)
	}
	assertClean(t, res, "testpass")
}
