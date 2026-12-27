package ai_test

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/ai"
	"github.com/williamthadd/api-auto-test/apps/api/internal/ai/aitest"
)

func attempt(r ai.Registration) ai.Attempt {
	r.HostID = "urn:uuid:0b2f9f3e-6f0e-4a53-9d52-0a4b7e0c1d2e"
	return ai.Attempt{State: strings.Repeat("s", 43), Verifier: strings.Repeat("v", 43), Nonce: "nonce", Callback: "http://127.0.0.1:5173/cb", Registration: r}
}

// answerOf opens a login page and returns what it leads back with.
func answerOf(t *testing.T, page string) url.Values {
	t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(page) //nolint:noctx // a test server
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	to, err := resp.Location()
	if err != nil {
		t.Fatalf("status %d: %v", resp.StatusCode, err)
	}
	return to.Query()
}

func logIn(t *testing.T, _ *aitest.Responses, c ai.Login, a ai.Attempt) (ai.Session, error) {
	t.Helper()
	return c.Finish(t.Context(), a, answerOf(t, c.LoginURL(a)))
}

func TestChatGPTLogin(t *testing.T) {
	srv := aitest.NewResponses(t, aitest.ChatGPT)
	c := ai.NewChatGPT(srv.URL)
	s, err := logIn(t, srv, c, attempt(ai.Registration{}))
	if err != nil {
		t.Fatal(err)
	}
	if s.Account != "person@example.test" || s.ClientID != "oaiapp_1" || s.Subject == "" || s.Refresh == "" || time.Until(s.Expires) < 59*time.Minute {
		t.Errorf("session = %+v", s)
	}

	// The next login uses the same registration and names the account.
	reg := ai.Registration{ClientID: s.ClientID, Subject: s.Subject, Account: s.Account}
	if s, err = logIn(t, srv, c, attempt(reg)); err != nil || s.ClientID != "oaiapp_1" {
		t.Errorf("second login = %+v, %v", s, err)
	}
	if q := srv.Logins()[1]; q.Get("login_hint") != s.Account || q.Has("agent_name_hint") {
		t.Errorf("second login = %v", q)
	}

	renewed, err := c.Renew(t.Context(), s)
	if err != nil || renewed.Token == s.Token || renewed.Refresh == s.Refresh || renewed.Subject != s.Subject {
		t.Errorf("renewed = %+v, %v", renewed, err)
	}
	var e *ai.Error
	if _, err = c.Renew(t.Context(), s); !errors.As(err, &e) || e.Kind != ai.KeyRejected {
		t.Errorf("renewed twice: %v", err)
	}
	srv.Broken = true
	if _, err = c.Renew(t.Context(), renewed); !errors.As(err, &e) || e.Kind != ai.Unavailable {
		t.Errorf("no login server: %v", err)
	}
	srv.Broken = false
	n := srv.LoggedIn()
	if err = c.End(t.Context(), renewed); err != nil || srv.LoggedIn() != n-1 {
		t.Errorf("logged out: %v, %d logins", err, srv.LoggedIn())
	}
}

func TestChatGPTLoginRefused(t *testing.T) {
	srv := aitest.NewResponses(t, aitest.ChatGPT)
	c := ai.NewChatGPT(srv.URL)
	claim := func(k string, v any) func() {
		return func() { srv.Claims = func(m map[string]any) { m[k] = v } }
	}
	for name, tc := range map[string]struct {
		set   func()
		reg   ai.Registration
		words string
	}{
		"canceled":        {func() { srv.Deny = true }, ai.Registration{}, "canceled"},
		"not allowed":     {func() { srv.Scope = "openid email" }, ai.Registration{}, "did not allow"},
		"other login":     {claim("nonce", "x"), ai.Registration{}, "another login"},
		"other app":       {claim("aud", []string{"oaiapp_9"}), ai.Registration{}, "another app"},
		"other issuer":    {claim("iss", "https://evil.test"), ai.Registration{}, "another app"},
		"expired":         {claim("exp", time.Now().Add(-time.Hour).Unix()), ai.Registration{}, "expired"},
		"another account": {func() {}, ai.Registration{ClientID: "oaiapp_1", Subject: "someone"}, "another ChatGPT account"},
	} {
		srv.Deny, srv.Scope, srv.Claims = false, "", nil
		tc.set()
		_, err := logIn(t, srv, c, attempt(tc.reg))
		var e *ai.Error
		if !errors.As(err, &e) || e.Kind != ai.Rejected || !strings.Contains(e.Message, tc.words) {
			t.Errorf("%s: %v", name, err)
		}
	}

	srv.Claims = nil
	a := attempt(ai.Registration{})
	answer := answerOf(t, c.LoginURL(a))
	a.Verifier = strings.Repeat("x", 43)
	var e *ai.Error
	if _, err := c.Finish(t.Context(), a, answer); !errors.As(err, &e) || strings.Contains(e.Message, answer.Get("code")) {
		t.Errorf("wrong verifier: %v", err)
	}
	answer = answerOf(t, c.LoginURL(attempt(ai.Registration{ClientID: "oaiapp_1"})))
	answer.Set("client_id", "oaiapp_2")
	if _, err := c.Finish(t.Context(), attempt(ai.Registration{ClientID: "oaiapp_1"}), answer); err == nil {
		t.Error("the client changed during a login")
	}

	srv.Forge = true
	if _, err := logIn(t, srv, c, attempt(ai.Registration{})); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Errorf("a token signed by someone else: %v", err)
	}
}

func TestOpenRouterLogin(t *testing.T) {
	srv := aitest.NewResponses(t, aitest.OpenRouter)
	c := ai.NewOpenRouter(srv.URL)
	s, err := logIn(t, srv, c, attempt(ai.Registration{}))
	if err != nil || !strings.HasPrefix(s.Token, "sk-or-v1-") || !s.Expires.IsZero() {
		t.Fatalf("session = %+v, %v", s, err)
	}
	if _, err = c.Models(t.Context(), s.Token); err != nil {
		t.Error(err)
	}
	if renewed, err := c.Renew(t.Context(), s); err != nil || renewed != s {
		t.Errorf("renewed = %+v, %v", renewed, err)
	}
	a := attempt(ai.Registration{})
	answer := answerOf(t, c.LoginURL(a))
	if _, err = c.Finish(t.Context(), a, answer); err != nil {
		t.Error(err)
	}
	if _, err = c.Finish(t.Context(), a, answer); err == nil || strings.Contains(err.Error(), answer.Get("code")) {
		t.Errorf("a code worked twice: %v", err)
	}
	if _, err = c.Finish(t.Context(), a, url.Values{"error": {"x"}}); err == nil {
		t.Error("an error worked")
	}
	srv.Broken = true
	var e *ai.Error
	if _, err = logIn(t, srv, c, attempt(ai.Registration{})); !errors.As(err, &e) || e.Kind != ai.Unavailable {
		t.Errorf("no login server: %v", err)
	}
}
