package main

import (
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // HTTP Digest (RFC 7616 MD5) requires MD5; test-only server
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Test-only OAuth clients. They protect nothing and must never be reused.
const (
	OAuthClientID           = "testbed-client" // access tokens live 1 h
	OAuthClientSecret       = "testbed-client-secret"
	OAuthShortClientID      = "testbed-short" // access tokens live 3 s (expiry mid-run tests)
	OAuthShortClientSecret  = "testbed-short-secret"
	OAuthLyingClientID      = "testbed-lying" // tokens live 2 s but claim 1 h (reactive refresh on 401)
	OAuthLyingClientSecret  = "testbed-lying-secret"
	DigestRealm             = "testbed"
	defaultSessionTTL       = time.Hour
	digestNonceLifetime     = 5 * time.Minute
	maxIssuedTokensRetained = 20000
)

// testUsers can log in at /login (and use the password grant: testuser only).
// Several accounts let tests show that each VU used its own dataset row.
var testUsers = map[string]string{
	BasicUser: BasicPass,
	"alice":   "alice-pw-1",
	"bob":     "bob-pw-2",
	"carol":   "carol-pw-3",
}

type oauthClient struct {
	secret string
	// actual is how long issued tokens really live; claimed is the expires_in sent to clients.
	actual, claimed time.Duration
}

var oauthClients = map[string]oauthClient{
	OAuthClientID:      {OAuthClientSecret, time.Hour, time.Hour},
	OAuthShortClientID: {OAuthShortClientSecret, 3 * time.Second, 3 * time.Second},
	OAuthLyingClientID: {OAuthLyingClientSecret, 2 * time.Second, time.Hour},
}

type accessToken struct {
	client, grant, scope, audience string
	expires                        time.Time
}

type session struct {
	user    string
	expires time.Time
}

// authState is the in-memory state behind /oauth, /login, /session and /auth/digest,
// plus counters tests read through /_testbed/auth-stats.
type authState struct {
	mu       sync.Mutex
	tokens   map[string]accessToken
	refresh  map[string]string // refresh token → client
	sessions map[string]session
	secret   []byte // signs digest nonces

	tokenRequests map[string]int // by grant type
	tokensIssued  int
	oauthOK       int
	oauth401      int
	seenTokens    map[string]bool

	loginsByUser  map[string]int
	sessionByUser map[string]int
	logins        int
	loginFailures int
	sessionOK     int
	session401    int
	seenSessions  map[string]bool

	digestChallenges int
	digestOK         int
}

func newAuthState() *authState {
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	a := &authState{secret: secret}
	a.reset()
	return a
}

func (a *authState) reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tokens = map[string]accessToken{}
	a.refresh = map[string]string{}
	a.sessions = map[string]session{}
	a.tokenRequests = map[string]int{}
	a.seenTokens = map[string]bool{}
	a.seenSessions = map[string]bool{}
	a.loginsByUser = map[string]int{}
	a.sessionByUser = map[string]int{}
	a.tokensIssued, a.oauthOK, a.oauth401 = 0, 0, 0
	a.logins, a.loginFailures, a.sessionOK, a.session401 = 0, 0, 0, 0
	a.digestChallenges, a.digestOK = 0, 0
}

func randomToken(prefix string) string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func (a *authState) routes(mux *http.ServeMux) {
	mux.HandleFunc("/auth/digest", a.digest)
	mux.HandleFunc("POST /oauth/token", a.oauthToken)
	mux.HandleFunc("/oauth/protected", a.oauthProtected)
	mux.HandleFunc("POST /login", a.login)
	mux.HandleFunc("/session/protected", a.sessionProtected)
	mux.HandleFunc("GET /_testbed/auth-stats", a.stats)
}

// --- digest (RFC 7616, MD5, qop=auth) ---------------------------------------------

func (a *authState) nonce(now time.Time) string {
	ts := strconv.FormatInt(now.UnixNano(), 16)
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(ts))
	return ts + "-" + hex.EncodeToString(mac.Sum(nil))[:24]
}

func (a *authState) nonceValid(nonce string, now time.Time) bool {
	ts, sig, ok := strings.Cut(nonce, "-")
	if !ok {
		return false
	}
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(ts))
	if !equal(sig, hex.EncodeToString(mac.Sum(nil))[:24]) {
		return false
	}
	n, err := strconv.ParseInt(ts, 16, 64)
	return err == nil && now.Sub(time.Unix(0, n)) < digestNonceLifetime
}

func md5hex(s string) string {
	sum := md5.Sum([]byte(s)) //nolint:gosec // see import
	return hex.EncodeToString(sum[:])
}

// parseDigestParams parses key=value pairs, where values may be quoted and contain commas.
func parseDigestParams(s string) map[string]string {
	out := map[string]string{}
	for len(s) > 0 {
		s = strings.TrimLeft(s, ", ")
		eq := strings.IndexByte(s, '=')
		if eq < 0 {
			break
		}
		key := strings.ToLower(strings.TrimSpace(s[:eq]))
		s = s[eq+1:]
		var val string
		if strings.HasPrefix(s, `"`) {
			end := strings.IndexByte(s[1:], '"')
			if end < 0 {
				break
			}
			val, s = s[1:1+end], s[end+2:]
		} else {
			end := strings.IndexByte(s, ',')
			if end < 0 {
				end = len(s)
			}
			val, s = strings.TrimSpace(s[:end]), s[end:]
		}
		out[key] = val
	}
	return out
}

func (a *authState) challenge(w http.ResponseWriter, stale bool) {
	a.mu.Lock()
	a.digestChallenges++
	a.mu.Unlock()
	v := fmt.Sprintf(`Digest realm=%q, qop="auth", nonce=%q, opaque="testbed-opaque", algorithm=MD5`, DigestRealm, a.nonce(time.Now()))
	if stale {
		v += ", stale=true"
	}
	w.Header().Set("WWW-Authenticate", v)
	writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
}

func (a *authState) digest(w http.ResponseWriter, r *http.Request) {
	header, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Digest ")
	if !ok {
		a.challenge(w, false)
		return
	}
	p := parseDigestParams(header)
	if !a.nonceValid(p["nonce"], time.Now()) {
		a.challenge(w, true)
		return
	}
	if !equal(p["username"], BasicUser) || p["realm"] != DigestRealm || p["qop"] != "auth" ||
		p["uri"] != r.RequestURI || p["nc"] == "" || p["cnonce"] == "" {
		a.challenge(w, false)
		return
	}
	ha1 := md5hex(BasicUser + ":" + DigestRealm + ":" + BasicPass)
	ha2 := md5hex(r.Method + ":" + p["uri"])
	want := md5hex(strings.Join([]string{ha1, p["nonce"], p["nc"], p["cnonce"], p["qop"], ha2}, ":"))
	if !equal(p["response"], want) {
		a.challenge(w, false)
		return
	}
	a.mu.Lock()
	a.digestOK++
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true, "method": r.Method, "scheme": "digest"})
}

// --- OAuth2 -----------------------------------------------------------------------

func oauthError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

// clientAuth reads client credentials from HTTP Basic or the form body.
func clientAuth(r *http.Request) (id, secret string) {
	if u, p, ok := r.BasicAuth(); ok {
		return u, p
	}
	return r.PostFormValue("client_id"), r.PostFormValue("client_secret")
}

func (a *authState) issue(client, grant, scope, audience string) map[string]any {
	c := oauthClients[client]
	tok := randomToken("tb_")
	a.tokens[tok] = accessToken{client: client, grant: grant, scope: scope, audience: audience, expires: time.Now().Add(c.actual)}
	a.tokensIssued++
	if len(a.tokens) > maxIssuedTokensRetained {
		now := time.Now()
		for k, v := range a.tokens {
			if now.After(v.expires) {
				delete(a.tokens, k)
			}
		}
	}
	resp := map[string]any{
		"access_token": tok, "token_type": "Bearer", "expires_in": int(c.claimed.Seconds()),
	}
	if scope != "" {
		resp["scope"] = scope
	}
	return resp
}

func (a *authState) oauthToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	id, secret := clientAuth(r)
	client, known := oauthClients[id]
	grant := r.PostFormValue("grant_type")
	scope, audience := r.PostFormValue("scope"), r.PostFormValue("audience")

	a.mu.Lock()
	defer a.mu.Unlock()
	a.tokenRequests[grant]++
	// Clients may omit the secret only for the password grant (public client).
	if !known || (secret != "" || grant != "password") && !equal(secret, client.secret) {
		oauthError(w, http.StatusUnauthorized, "invalid_client")
		return
	}
	switch grant {
	case "client_credentials":
		writeJSON(w, http.StatusOK, a.issue(id, grant, scope, audience))
	case "password":
		if !equal(r.PostFormValue("username"), BasicUser) || !equal(r.PostFormValue("password"), BasicPass) {
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		resp := a.issue(id, grant, scope, audience)
		rt := randomToken("rt_")
		a.refresh[rt] = id
		resp["refresh_token"] = rt
		writeJSON(w, http.StatusOK, resp)
	case "refresh_token":
		rt := r.PostFormValue("refresh_token")
		owner, ok := a.refresh[rt]
		if !ok || owner != id {
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		delete(a.refresh, rt) // rotation: a refresh token works once
		resp := a.issue(id, grant, scope, audience)
		next := randomToken("rt_")
		a.refresh[next] = id
		resp["refresh_token"] = next
		writeJSON(w, http.StatusOK, resp)
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type")
	}
}

func (a *authState) oauthProtected(w http.ResponseWriter, r *http.Request) {
	tok, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	a.mu.Lock()
	defer a.mu.Unlock()
	t, ok := a.tokens[tok]
	switch {
	case tok == "" || !ok:
		a.oauth401++
		w.Header().Set("WWW-Authenticate", `Bearer realm="testbed", error="invalid_token"`)
		oauthError(w, http.StatusUnauthorized, "invalid_token")
	case time.Now().After(t.expires):
		a.oauth401++
		w.Header().Set("WWW-Authenticate", `Bearer realm="testbed", error="invalid_token", error_description="expired"`)
		oauthError(w, http.StatusUnauthorized, "token_expired")
	default:
		a.oauthOK++
		a.seenTokens[tok] = true
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": true, "client": t.client, "grant": t.grant, "scope": t.scope, "audience": t.audience,
		})
	}
}

// --- login + sessions -----------------------------------------------------------------

// login accepts JSON {"username","password"} or a form, and returns the session token
// in the JSON body (variant=json, default), the X-Auth-Token header or a cookie.
func (a *authState) login(w http.ResponseWriter, r *http.Request) {
	var user, pass string
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var body struct{ Username, Password string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body) != nil {
			oauthError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		user, pass = body.Username, body.Password
	} else {
		user, pass = r.PostFormValue("username"), r.PostFormValue("password")
	}
	if want, ok := testUsers[user]; !ok || !equal(pass, want) {
		a.mu.Lock()
		a.loginFailures++
		a.mu.Unlock()
		oauthError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	ttl := defaultSessionTTL
	if n, err := strconv.Atoi(r.URL.Query().Get("ttl")); err == nil && n > 0 {
		ttl = time.Duration(n) * time.Second
	}
	tok := randomToken("sess_")
	a.mu.Lock()
	a.sessions[tok] = session{user: user, expires: time.Now().Add(ttl)}
	a.logins++
	a.loginsByUser[user]++
	a.mu.Unlock()

	switch r.URL.Query().Get("variant") {
	case "header":
		w.Header().Set("X-Auth-Token", tok)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "cookie":
		// Not Secure on purpose: this test-only server speaks plain HTTP on localhost, and a Secure cookie would never be sent back.
		http.SetCookie(w, &http.Cookie{Name: "session", Value: tok, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(ttl.Seconds())}) //nolint:gosec // see above
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"token": tok, "expiresIn": int(ttl.Seconds())})
	}
}

// sessionProtected accepts the session token as a bearer token, an X-Auth-Token header or the session cookie.
func (a *authState) sessionProtected(w http.ResponseWriter, r *http.Request) {
	via, tok := "", ""
	if t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		via, tok = "bearer", t
	} else if t := r.Header.Get("X-Auth-Token"); t != "" {
		via, tok = "header", t
	} else if c, err := r.Cookie("session"); err == nil {
		via, tok = "cookie", c.Value
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessions[tok]
	if tok == "" || !ok || time.Now().After(s.expires) {
		a.session401++
		oauthError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	a.sessionOK++
	a.sessionByUser[s.user]++
	a.seenSessions[tok] = true
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true, "via": via, "user": s.user})
}

// --- introspection ------------------------------------------------------------------------

func (a *authState) stats(w http.ResponseWriter, _ *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	grants := map[string]int{}
	for k, v := range a.tokenRequests {
		grants[k] = v
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"oauth": map[string]any{
			"tokenRequests": grants, "tokensIssued": a.tokensIssued, "protectedOK": a.oauthOK,
			"protected401": a.oauth401, "distinctTokensSeen": len(a.seenTokens),
		},
		"login": map[string]any{
			"logins": a.logins, "loginFailures": a.loginFailures, "protectedOK": a.sessionOK,
			"loginsByUser": a.loginsByUser, "protectedByUser": a.sessionByUser,
			"protected401": a.session401, "distinctSessionsSeen": len(a.seenSessions),
		},
		"digest": map[string]any{"challenges": a.digestChallenges, "ok": a.digestOK},
	})
}
