package ai

import (
	"cmp"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/url"
	"slices"
	"strings"
	"time"
)

// "Sign in with ChatGPT" lets a person use their ChatGPT plan in an app that runs
// on their own computer: https://developers.openai.com/siwc/token-sharing-open-source

const (
	chatGPTAuth     = "https://auth.openai.com"
	chatGPTApp      = "Bichon Test"
	chatGPTNew      = "dynamic_agent_client" // the client of a first login
	chatGPTUse      = "chatgpt.tokens.use.direct"
	chatGPTScopes   = "openid profile email offline_access resource.invoke " + chatGPTUse
	chatGPTResource = "https://api.openai.com/v1"
	clockSkew       = 2 * time.Minute
)

// chatGPTEnded are the answers to a renewal after which only a new login helps.
var chatGPTEnded = []string{"invalid_grant", "invalid_refresh_token", "token_expired", "refresh_token_expired",
	"refresh_token_invalidated", "refresh_token_reused"}

// ChatGPT is OpenAI, paid by the ChatGPT plan of the person.
type ChatGPT struct {
	*Responses
	auth string // also the issuer of the tokens
}

// NewChatGPT returns the client for a ChatGPT plan. baseURL is empty except in tests.
func NewChatGPT(baseURL string) *ChatGPT {
	c := &ChatGPT{auth: cmp.Or(baseURL, chatGPTAuth),
		Responses: &Responses{name: "ChatGPT", api: cmp.Or(baseURL, openAIAPI) + "/v1", http: httpClient(), group: true}}
	c.models = c.list
	return c
}

func (c *ChatGPT) list(ctx context.Context, token string) ([]Model, error) {
	var list struct {
		Models []struct {
			Slug       string `json:"slug"`
			Name       string `json:"display_name"`
			Visibility string `json:"visibility"`
		} `json:"models"`
	}
	if err := c.get(ctx, token, c.api+"/models", &list); err != nil {
		return nil, err
	}
	var out []Model // in the order of ChatGPT
	for _, m := range list.Models {
		if m.Visibility == "list" {
			out = append(out, Model{ID: m.Slug, Name: cmp.Or(m.Name, m.Slug)})
		}
	}
	return out, nil
}

// LoginURL implements Login.
func (c *ChatGPT) LoginURL(a Attempt) string {
	q := url.Values{
		"client_id": {cmp.Or(a.Registration.ClientID, chatGPTNew)}, "ext_agent_host_id": {a.Registration.HostID},
		"response_type": {"code"}, "redirect_uri": {a.Callback}, "scope": {chatGPTScopes}, "resource": {chatGPTResource},
		"state": {a.State}, "nonce": {a.Nonce}, "code_challenge": {challenge(a.Verifier)}, "code_challenge_method": {"S256"},
	}
	if a.Registration.ClientID == "" {
		q.Set("agent_name_hint", chatGPTApp)
	} else if a.Registration.Account != "" {
		q.Set("login_hint", a.Registration.Account)
	}
	return c.auth + "/api/accounts/authorize?" + q.Encode()
}

type chatGPTTokens struct {
	Access    string `json:"access_token"`
	Refresh   string `json:"refresh_token"`
	ID        string `json:"id_token"`
	ExpiresIn int64  `json:"expires_in"`
	Scope     string `json:"scope"`
}

func (t chatGPTTokens) expires() time.Time {
	return time.Now().UTC().Add(time.Duration(t.ExpiresIn) * time.Second).Truncate(time.Second)
}

func (c *ChatGPT) tokens(ctx context.Context, form url.Values) (t chatGPTTokens, code string, err error) {
	form.Set("resource", chatGPTResource)
	code, err = c.exchange(ctx, c.auth+"/api/accounts/oauth/token", "application/x-www-form-urlencoded", []byte(form.Encode()), &t)
	if err == nil && (t.Access == "" || t.ExpiresIn <= 0) {
		err = refused("The answer of ChatGPT is not complete. Try again.")
	}
	return t, code, err
}

// Finish implements Login.
func (c *ChatGPT) Finish(ctx context.Context, a Attempt, answer url.Values) (Session, error) {
	if problem := denied(c.name, answer); problem != "" {
		return Session{}, refused("%s", problem)
	}
	reg := a.Registration
	id := answer.Get("client_id")
	switch {
	case reg.ClientID == "" && (id == "" || id == chatGPTNew):
		return Session{}, refused("ChatGPT did not register this app. Try again.")
	case reg.ClientID != "" && id != "" && id != reg.ClientID:
		return Session{}, refused("This is another ChatGPT account than before. Choose “Use another account” for it.")
	}
	id = cmp.Or(reg.ClientID, id)
	t, _, err := c.tokens(ctx, url.Values{"grant_type": {"authorization_code"}, "client_id": {id}, "code": {answer.Get("code")},
		"code_verifier": {a.Verifier}, "redirect_uri": {a.Callback}})
	if err != nil {
		return Session{}, err
	}
	who, err := c.verify(ctx, t.ID, id, a.Nonce)
	if err != nil {
		return Session{}, err
	}
	if reg.Subject != "" && who.Subject != reg.Subject {
		return Session{}, refused("This is another ChatGPT account than before. Choose “Use another account” for it.")
	}
	if !slices.Contains(strings.Fields(t.Scope), chatGPTUse) {
		return Session{}, refused("ChatGPT did not allow this app to use your plan. Log in again and allow it, or use an API key of OpenAI.")
	}
	return Session{Token: t.Access, Refresh: t.Refresh, Expires: t.expires(), ClientID: id, Subject: who.Subject, Account: who.Email}, nil
}

// Renew implements Login. Each refresh token works once, so the result has to be kept.
func (c *ChatGPT) Renew(ctx context.Context, s Session) (Session, error) {
	ended := &Error{Kind: KeyRejected, Message: "The login at ChatGPT has ended. Connect it again under “Providers”."}
	if s.Refresh == "" {
		return Session{}, ended
	}
	t, code, err := c.tokens(ctx, url.Values{"grant_type": {"refresh_token"}, "client_id": {s.ClientID}, "refresh_token": {s.Refresh}})
	if slices.Contains(chatGPTEnded, code) {
		return Session{}, ended
	}
	if err != nil {
		return Session{}, err
	}
	s.Token, s.Expires, s.Refresh = t.Access, t.expires(), cmp.Or(t.Refresh, s.Refresh)
	return s, nil
}

// End implements Login.
func (c *ChatGPT) End(ctx context.Context, s Session) error {
	if s.Refresh == "" {
		return nil
	}
	var conf struct {
		Revoke string `json:"revocation_endpoint"`
	}
	if err := c.get(ctx, "", c.auth+"/.well-known/openid-configuration", &conf); err != nil {
		return err
	}
	if !strings.HasPrefix(conf.Revoke, c.auth+"/") {
		return errors.New("chatgpt names no address to log out at")
	}
	_, err := c.exchange(ctx, conf.Revoke, "application/x-www-form-urlencoded", []byte(url.Values{"token": {s.Refresh},
		"token_type_hint": {"refresh_token"}, "client_id": {s.ClientID}}.Encode()), nil)
	return err
}

// identity is who logged in, from a verified ID token.
type identity struct {
	Issuer   string   `json:"iss"`
	Audience audience `json:"aud"`
	Expires  float64  `json:"exp"`
	Nonce    string   `json:"nonce"`
	Subject  string   `json:"sub"`
	Email    string   `json:"email"`
}

// audience is a string or a list of them.
type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*a = audience{one}
		return nil
	}
	return json.Unmarshal(b, (*[]string)(a))
}

// verify checks the signature of an ID token and that it was made for this login.
func (c *ChatGPT) verify(ctx context.Context, token, clientID, nonce string) (identity, error) {
	bad := func(why string) (identity, error) {
		return identity{}, refused("The answer of ChatGPT cannot be trusted (%s). Try again.", why)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return bad("no valid ID token")
	}
	var head struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	var who identity
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !decodePart(parts[0], &head) || !decodePart(parts[1], &who) || head.Alg != "RS256" {
		return bad("no valid ID token")
	}
	var keys struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			Use string `json:"use"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := c.get(ctx, "", c.auth+"/.well-known/jwks.json", &keys); err != nil {
		return identity{}, err
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	signed := false
	for _, k := range keys.Keys {
		n, errN := base64.RawURLEncoding.DecodeString(k.N)
		e, errE := base64.RawURLEncoding.DecodeString(k.E)
		if k.Kty != "RSA" || k.Kid != head.Kid || k.Use != "" && k.Use != "sig" || errN != nil || errE != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		key := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		signed = signed || rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], signature) == nil
	}
	switch {
	case !signed:
		return bad("wrong signature")
	case who.Issuer != c.auth || !slices.Contains(who.Audience, clientID) || who.Subject == "":
		return bad("made for another app")
	case who.Nonce != nonce:
		return bad("made for another login")
	case time.Unix(int64(who.Expires), 0).Before(time.Now().Add(-clockSkew)):
		return bad("expired; check the clock of this computer")
	}
	return who, nil
}

func decodePart(s string, v any) bool {
	b, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil && json.Unmarshal(b, v) == nil
}

var _ = []Login{(*ChatGPT)(nil), (*OpenRouter)(nil)}
