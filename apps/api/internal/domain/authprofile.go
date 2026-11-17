package domain

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// AuthType is an auth profile type (PROMPT.md §3.2).
type AuthType string

// Auth profile types.
const (
	AuthTypeNone                    AuthType = "none"
	AuthTypeBearer                  AuthType = "bearer"
	AuthTypeBasic                   AuthType = "basic"
	AuthTypeDigest                  AuthType = "digest"
	AuthTypeAPIKey                  AuthType = "api_key"
	AuthTypeOAuth2ClientCredentials AuthType = "oauth2_client_credentials" //nolint:gosec // type name, not a credential
	AuthTypeOAuth2Password          AuthType = "oauth2_password"
	AuthTypeLoginFlow               AuthType = "login_flow"
	AuthTypeCookieSession           AuthType = "cookie_session"
)

// SecretState describes a stored secret without revealing it.
type SecretState struct {
	HasValue bool `json:"hasValue"`
}

// AuthProfile is a reusable auth configuration. Config holds only non-secret
// settings; Secrets lists which secret keys have stored values.
type AuthProfile struct {
	ID      uint64                 `json:"id"`
	Name    string                 `json:"name"`
	Type    AuthType               `json:"type"`
	Config  json.RawMessage        `json:"config"`
	Secrets map[string]SecretState `json:"secrets"`
	Timestamps
}

// AuthURLs returns the URL templates a profile calls to obtain credentials
// (token endpoint, login request). Static types return none. The caller
// resolves non-secret variables and applies the target guard to each.
func (p AuthProfile) AuthURLs() []string {
	switch p.Type {
	case AuthTypeOAuth2ClientCredentials, AuthTypeOAuth2Password:
		var c OAuth2Config
		if json.Unmarshal(p.Config, &c) == nil && c.TokenURL != "" {
			return []string{c.TokenURL}
		}
	case AuthTypeLoginFlow:
		var c LoginFlowConfig
		if json.Unmarshal(p.Config, &c) == nil && c.Request.URL != "" {
			return []string{c.Request.URL}
		}
	case AuthTypeCookieSession:
		var c CookieSessionConfig
		if json.Unmarshal(p.Config, &c) == nil && c.Login != nil && c.Login.URL != "" {
			return []string{c.Login.URL}
		}
	}
	return nil
}

// AuthProfileInput creates or replaces a profile. In Secrets a string sets the
// value, null deletes it, and an absent key keeps the stored value.
type AuthProfileInput struct {
	Name    string             `json:"name"`
	Type    AuthType           `json:"type"`
	Config  json.RawMessage    `json:"config"`
	Secrets map[string]*string `json:"secrets"`
}

// Non-secret configuration per type. Strings may contain {{templates}}.

// BearerConfig configures bearer auth (secret: token).
type BearerConfig struct {
	Prefix     string `json:"prefix"`
	HeaderName string `json:"headerName"`
}

// UsernameConfig configures basic and digest auth (secret: password).
type UsernameConfig struct {
	Username string `json:"username"`
}

// APIKeyConfig configures an API key sent as header or query parameter (secret: value).
type APIKeyConfig struct {
	In   string `json:"in"` // header | query
	Name string `json:"name"`
}

// OAuth2Config configures client-credentials and password grants
// (secrets: clientSecret; password for the password grant).
type OAuth2Config struct {
	TokenURL   string `json:"tokenUrl"`
	ClientID   string `json:"clientId"`
	Username   string `json:"username,omitempty"` // password grant only
	Scope      string `json:"scope,omitempty"`
	Audience   string `json:"audience,omitempty"`
	ClientAuth string `json:"clientAuth"` // body | basic
	// ExtraParams are further form fields the token endpoint needs, sent with the password and
	// client-credentials grants (not with a refresh). They are configuration, not secrets.
	ExtraParams []KV `json:"extraParams,omitempty"`
}

// oauthReservedParams are token-request fields the profile sets itself.
var oauthReservedParams = []string{"grant_type", "client_id", "client_secret", "username", "password", "refresh_token", "scope", "audience"}

// maxOAuthExtraParams bounds ExtraParams.
const maxOAuthExtraParams = 20

// LoginRequest is an arbitrary templated request performed to log in.
// Secrets of the profile are referenced as {{$auth.<key>}}.
type LoginRequest struct {
	Method   string   `json:"method"`
	URL      string   `json:"url"`
	Headers  []KV     `json:"headers"`
	BodyType BodyType `json:"bodyType"` // none | json | raw | form_urlencoded
	Body     string   `json:"body"`
}

// LoginExtract says where the token is found in the login response.
type LoginExtract struct {
	From string `json:"from"` // json | header | cookie
	Path string `json:"path,omitempty"`
	Name string `json:"name,omitempty"`
}

// LoginApply says how the extracted value is attached to requests.
type LoginApply struct {
	As     string `json:"as"` // bearer | header | cookie
	Name   string `json:"name,omitempty"`
	Prefix string `json:"prefix,omitempty"`
}

// LoginFlowConfig configures a custom login flow.
type LoginFlowConfig struct {
	Request LoginRequest `json:"request"`
	Extract LoginExtract `json:"extract"`
	Apply   LoginApply   `json:"apply"`
	// Scope "once" logs in during setup and shares the token with all VUs;
	// "per-vu" logs in lazily in every VU (typically with dataset credentials).
	Scope string `json:"scope"`
	// TTLSeconds forces a re-login after this long when the token has no
	// expiry information (0 = only on expiry hints).
	TTLSeconds int `json:"ttlSeconds,omitempty"`
}

// CookieSessionConfig keeps a per-VU cookie jar, optionally primed by a login request.
type CookieSessionConfig struct {
	Login *LoginRequest `json:"login,omitempty"`
}

type authTypeSpec struct {
	secretKeys []string // fixed allowed keys; nil means free-form names
	required   []string
	normalize  func(cfg json.RawMessage, v *Validator) any
}

var authTypes = map[AuthType]authTypeSpec{
	AuthTypeNone: {secretKeys: []string{}, normalize: func(cfg json.RawMessage, v *Validator) any {
		var c struct{}
		decodeConfig(cfg, &c, v)
		return c
	}},
	AuthTypeBearer: {secretKeys: []string{"token"}, required: []string{"token"}, normalize: func(cfg json.RawMessage, v *Validator) any {
		c := BearerConfig{Prefix: "Bearer", HeaderName: "Authorization"}
		decodeConfig(cfg, &c, v)
		c.HeaderName = strings.TrimSpace(c.HeaderName)
		v.Check(headerToken.MatchString(c.HeaderName), "config.headerName", "is not a valid header name")
		v.Check(len(c.Prefix) <= 64 && !strings.ContainsAny(c.Prefix, "\r\n"), "config.prefix", "must be at most 64 characters on one line")
		return c
	}},
	AuthTypeBasic:  {secretKeys: []string{"password"}, required: []string{"password"}, normalize: normalizeUsername},
	AuthTypeDigest: {secretKeys: []string{"password"}, required: []string{"password"}, normalize: normalizeUsername},
	AuthTypeAPIKey: {secretKeys: []string{"value"}, required: []string{"value"}, normalize: func(cfg json.RawMessage, v *Validator) any {
		c := APIKeyConfig{In: "header"}
		decodeConfig(cfg, &c, v)
		v.Check(c.In == "header" || c.In == "query", "config.in", "must be header or query")
		if v.Check(c.Name != "" && len(c.Name) <= 256, "config.name", "is required (max 256)") && c.In == "header" {
			v.Check(headerToken.MatchString(c.Name), "config.name", "is not a valid header name")
		}
		return c
	}},
	AuthTypeOAuth2ClientCredentials: {secretKeys: []string{"clientSecret"}, required: []string{"clientSecret"}, normalize: func(cfg json.RawMessage, v *Validator) any {
		return normalizeOAuth2(cfg, v, false)
	}},
	AuthTypeOAuth2Password: {secretKeys: []string{"password", "clientSecret"}, required: []string{"password"}, normalize: func(cfg json.RawMessage, v *Validator) any {
		return normalizeOAuth2(cfg, v, true)
	}},
	AuthTypeLoginFlow: {normalize: func(cfg json.RawMessage, v *Validator) any {
		c := LoginFlowConfig{Scope: "once"}
		decodeConfig(cfg, &c, v)
		validateLoginRequest(v, "config.request", &c.Request)
		switch c.Extract.From {
		case "json":
			v.Check(ValidJSONPath(c.Extract.Path), "config.extract.path", "must be a JSONPath like $.access_token")
		case "header", "cookie":
			v.Check(c.Extract.Name != "" && len(c.Extract.Name) <= 256, "config.extract.name", "is required")
		default:
			v.Addf("config.extract.from", "must be json, header or cookie")
		}
		switch c.Apply.As {
		case "bearer":
			if c.Apply.Prefix == "" {
				c.Apply.Prefix = "Bearer"
			}
		case "header":
			v.Check(headerToken.MatchString(c.Apply.Name), "config.apply.name", "is not a valid header name")
		case "cookie":
			v.Check(c.Apply.Name != "" && !strings.ContainsAny(c.Apply.Name, "=; "), "config.apply.name", "is not a valid cookie name")
		default:
			v.Addf("config.apply.as", "must be bearer, header or cookie")
		}
		v.Check(c.Scope == "once" || c.Scope == "per-vu", "config.scope", "must be once or per-vu")
		v.Check(c.TTLSeconds >= 0 && c.TTLSeconds <= 86_400, "config.ttlSeconds", "must be between 0 and 86400")
		return c
	}},
	AuthTypeCookieSession: {normalize: func(cfg json.RawMessage, v *Validator) any {
		var c CookieSessionConfig
		decodeConfig(cfg, &c, v)
		if c.Login != nil {
			validateLoginRequest(v, "config.login", c.Login)
		}
		return c
	}},
}

// AuthTypes lists the supported types in a stable order.
func AuthTypes() []AuthType {
	out := make([]AuthType, 0, len(authTypes))
	for t := range authTypes {
		out = append(out, t)
	}
	slices.Sort(out)
	return out
}

func decodeConfig(cfg json.RawMessage, dst any, v *Validator) {
	if len(cfg) == 0 || string(cfg) == "null" {
		return
	}
	if err := strictUnmarshal(cfg, dst); err != nil {
		v.Addf("config", "invalid for this auth type: %s", err.Error())
	}
}

func normalizeUsername(cfg json.RawMessage, v *Validator) any {
	var c UsernameConfig
	decodeConfig(cfg, &c, v)
	v.Check(c.Username != "" && len(c.Username) <= 256, "config.username", "is required (max 256)")
	return c
}

func normalizeOAuth2(cfg json.RawMessage, v *Validator, password bool) any {
	c := OAuth2Config{ClientAuth: "body"}
	decodeConfig(cfg, &c, v)
	ValidateTargetURL(v, "config.tokenUrl", c.TokenURL, "https", "http")
	v.Check(c.ClientID != "" && len(c.ClientID) <= 256, "config.clientId", "is required (max 256)")
	v.Check(c.ClientAuth == "body" || c.ClientAuth == "basic", "config.clientAuth", "must be body or basic")
	v.Check(len(c.Scope) <= 1024 && len(c.Audience) <= 1024, "config", "scope and audience must be at most 1024 bytes")
	if password {
		v.Check(c.Username != "" && len(c.Username) <= 256, "config.username", "is required (max 256)")
	} else {
		v.Check(c.Username == "", "config.username", "is only used by the password grant")
	}
	if v.Check(len(c.ExtraParams) <= maxOAuthExtraParams, "config.extraParams", fmt.Sprintf("must have at most %d entries", maxOAuthExtraParams)) {
		ValidateKVs(v, "config.extraParams", c.ExtraParams, KVQuery)
		for i, kv := range c.ExtraParams {
			name := strings.ToLower(strings.TrimSpace(kv.Key))
			f := fmt.Sprintf("config.extraParams[%d].key", i)
			if v.Check(name != "", f, "is required") {
				v.Check(!slices.Contains(oauthReservedParams, name), f, fmt.Sprintf("%q is set by the profile itself", kv.Key))
			}
		}
	}
	return c
}

func validateLoginRequest(v *Validator, field string, r *LoginRequest) {
	r.Method = strings.ToUpper(r.Method)
	if r.Method == "" {
		r.Method = "POST"
	}
	if r.BodyType == "" {
		r.BodyType = BodyNone
	}
	if r.Headers == nil {
		r.Headers = []KV{}
	}
	v.Check(slices.Contains(Methods, r.Method), field+".method", "is not a supported method")
	ValidateTargetURL(v, field+".url", r.URL, "https", "http")
	ValidateKVs(v, field+".headers", r.Headers, KVHeader)
	switch r.BodyType {
	case BodyNone, BodyJSON, BodyRaw, BodyFormURLEncoded:
	default:
		v.Addf(field+".bodyType", "must be none, json, raw or form_urlencoded")
	}
	v.Check(len(r.Body) <= 64<<10, field+".body", "must be at most 65536 bytes")
}

// NormalizeAuthConfig validates config for type t and returns its canonical JSON.
func NormalizeAuthConfig(t AuthType, cfg json.RawMessage) (json.RawMessage, error) {
	spec, ok := authTypes[t]
	if !ok {
		return nil, Invalid("type", "must be one of %s", joinTypes())
	}
	var v Validator
	normalized := spec.normalize(cfg, &v)
	if err := v.Err(); err != nil {
		return nil, err
	}
	out, err := json.Marshal(normalized)
	if err != nil {
		return nil, fmt.Errorf("encode auth config: %w", err)
	}
	return out, nil
}

// ValidateAuthSecrets checks the secret changes in an input against type t.
// existing holds the keys currently stored. It returns the keys that must be
// removed because type t does not allow them (e.g. after a type change).
func ValidateAuthSecrets(t AuthType, changes map[string]*string, existing []string) (drop []string, err error) {
	spec, ok := authTypes[t]
	if !ok {
		return nil, Invalid("type", "must be one of %s", joinTypes())
	}
	allowed := func(k string) bool {
		if spec.secretKeys == nil {
			return IdentifierRe.MatchString(k) && !strings.Contains(k, "-")
		}
		return slices.Contains(spec.secretKeys, k)
	}

	var v Validator
	if len(changes) > 20 {
		v.Addf("secrets", "must have at most 20 entries")
	}
	keys := make([]string, 0, len(changes))
	for k := range changes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !allowed(k) {
			if spec.secretKeys == nil {
				v.Addf("secrets."+k, "secret names must be letters, digits or _ (max 64)")
			} else {
				v.Addf("secrets."+k, "is not a secret of %s profiles (allowed: %s)", t, strings.Join(spec.secretKeys, ", "))
			}
			continue
		}
		if val := changes[k]; val != nil {
			v.Check(len(*val) <= MaxSecretValueBytes, "secrets."+k, fmt.Sprintf("must be at most %d bytes", MaxSecretValueBytes))
			v.Check(*val != "", "secrets."+k, "must not be empty (use null to delete)")
		}
	}

	final := map[string]bool{}
	for _, k := range existing {
		if allowed(k) {
			final[k] = true
		} else {
			drop = append(drop, k)
		}
	}
	for k, val := range changes {
		if !allowed(k) {
			continue
		}
		final[k] = val != nil
	}
	for _, k := range spec.required {
		v.Check(final[k], "secrets."+k, "is required for "+string(t)+" profiles")
	}
	return drop, v.Err()
}

func joinTypes() string {
	ts := AuthTypes()
	s := make([]string, len(ts))
	for i, t := range ts {
		s[i] = string(t)
	}
	return strings.Join(s, ", ")
}
