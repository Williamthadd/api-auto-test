package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Login is a provider that a person can log in to in the browser, instead of
// entering a key.
type Login interface {
	// LoginURL is the page to open. It leads back to a.Callback.
	LoginURL(a Attempt) string
	// Finish turns the answer of that page into a session.
	Finish(ctx context.Context, a Attempt, answer url.Values) (Session, error)
	// Renew returns s with a new token. An error of kind KeyRejected means that the
	// person has to log in again.
	Renew(ctx context.Context, s Session) (Session, error)
	// End logs out at the provider.
	End(ctx context.Context, s Session) error
}

// Attempt is a login that has been started. State, Verifier and Nonce are random
// and used once.
type Attempt struct {
	State, Verifier, Nonce string
	Callback               string // where the page leads back to
	Registration           Registration
}

// Registration is how ChatGPT knows this app. It is kept when the person logs out.
type Registration struct {
	HostID   string // this installation; random
	ClientID string // empty before the first login
	Subject  string // the account that ClientID belongs to
	Account  string // its email address
}

// Session is a login. It holds credentials.
type Session struct {
	Token    string    `json:"token"`
	Refresh  string    `json:"refresh,omitempty"`
	Expires  time.Time `json:"expires,omitzero"` // of the token; zero: never
	ClientID string    `json:"clientId,omitempty"`
	Subject  string    `json:"subject,omitempty"`
	Account  string    `json:"account,omitempty"` // what the person sees of it
}

// refused is a login that did not work, for a reason the person can understand.
func refused(format string, args ...any) error {
	return &Error{Kind: Rejected, Message: fmt.Sprintf(format, args...)}
}

func challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// denied says why a login page led back without a code; empty: it has one.
func denied(name string, answer url.Values) string {
	switch reason := answer.Get("error"); {
	case reason == "access_denied":
		return "The login was canceled at " + name + "."
	case reason != "" || answer.Get("code") == "":
		return "The login at " + name + " did not work. Try again."
	}
	return ""
}

// --- OpenRouter ---------------------------------------------------------

// OpenRouter passes requests on to the models of many companies.
type OpenRouter struct {
	*Responses
	site string
}

// NewOpenRouter returns the client for OpenRouter. baseURL is empty except in tests.
func NewOpenRouter(baseURL string) *OpenRouter {
	site := openRouterAPI
	if baseURL != "" {
		site = baseURL
	}
	c := &OpenRouter{Responses: &Responses{name: "OpenRouter", api: site + "/api/v1", http: httpClient(), ids: true}, site: site}
	c.models = c.list
	return c
}

func (c *OpenRouter) list(ctx context.Context, token string) ([]Model, error) {
	// Everyone may see the list of models, so it does not tell whether the key is valid.
	var key struct{}
	if err := c.get(ctx, token, c.api+"/key", &key); err != nil {
		return nil, err
	}
	var list struct {
		Data []struct {
			ID        string   `json:"id"`
			Name      string   `json:"name"`
			Endpoints []string `json:"endpoints"`
		} `json:"data"`
	}
	if err := c.get(ctx, token, c.api+"/models?supported_parameters=tools", &list); err != nil {
		return nil, err
	}
	var out []Model
	for _, m := range list.Data {
		// Some variants only answer hours later.
		if strings.HasSuffix(m.ID, ":batch") || len(m.Endpoints) > 0 && !strings.Contains(strings.Join(m.Endpoints, " "), "/responses") {
			continue
		}
		name := m.Name
		if name == "" {
			name = m.ID
		}
		out = append(out, Model{ID: m.ID, Name: name})
	}
	sortByName(out, openRouterDefault)
	return out, nil
}

// LoginURL implements Login.
func (c *OpenRouter) LoginURL(a Attempt) string {
	return c.site + "/auth?" + url.Values{
		"callback_url": {a.Callback}, "state": {a.State}, "key_label": {"Bichon Test"},
		"code_challenge": {challenge(a.Verifier)}, "code_challenge_method": {"S256"},
	}.Encode()
}

// Finish implements Login. The result is a normal API key, made for this app.
func (c *OpenRouter) Finish(ctx context.Context, a Attempt, answer url.Values) (Session, error) {
	if problem := denied(c.name, answer); problem != "" {
		return Session{}, refused("%s", problem)
	}
	body, err := json.Marshal(map[string]string{"code": answer.Get("code"), "code_verifier": a.Verifier, "code_challenge_method": "S256"})
	if err != nil {
		return Session{}, fmt.Errorf("encode login: %w", err)
	}
	var out struct {
		Key string `json:"key"`
	}
	if _, err := c.exchange(ctx, c.api+"/auth/keys", "application/json", body, &out); err != nil {
		return Session{}, err
	}
	if out.Key == "" {
		return Session{}, refused("OpenRouter did not return a key. Try again.")
	}
	return Session{Token: out.Key}, nil
}

// Renew implements Login: the key does not expire.
func (c *OpenRouter) Renew(_ context.Context, s Session) (Session, error) { return s, nil }

// End implements Login. A key cannot delete itself; the person can, at OpenRouter.
func (c *OpenRouter) End(context.Context, Session) error { return nil }

// exchange posts a login to the provider and reads the answer into v. If it was
// refused, code says why. Errors do not quote what was sent.
func (c *Responses) exchange(ctx context.Context, address, contentType string, body []byte, v any) (code string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("login request to %s: %w", c.name, err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", unreachable(ctx, c.name, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	if err != nil {
		return "", unreachable(ctx, c.name, err)
	}
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode >= http.StatusInternalServerError || resp.StatusCode == http.StatusTooManyRequests {
			return "", failure(c.name, resp.StatusCode, "", "")
		}
		var oauth struct { // OAuth has the code in "error"; others have an object there
			Error json.RawMessage `json:"error"`
		}
		if json.Unmarshal(b, &oauth) == nil && json.Unmarshal(oauth.Error, &code) != nil {
			code, _ = errorOf(b)
		}
		return code, refused("%s did not accept the login. Try again.", c.name)
	}
	if v != nil && json.Unmarshal(b, v) != nil {
		return "", &Error{Kind: Unavailable, Message: "The answer of " + c.name + " could not be read. Try again."}
	}
	return "", nil
}
