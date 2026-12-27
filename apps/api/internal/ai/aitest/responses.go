package aitest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Kind is which provider a Responses server behaves like.
type Kind string

// The providers with the Responses API.
const (
	OpenAI     Kind = "openai"
	ChatGPT    Kind = "chatgpt"
	OpenRouter Kind = "openrouter"
)

// Responses is a server that behaves like a provider with the Responses API, with
// the login of ChatGPT or OpenRouter.
type Responses struct {
	*httptest.Server
	Kind Kind
	// Deny makes the person cancel the login.
	Deny bool
	// Account is who logs in at ChatGPT.
	Account string
	// Lifetime is how long a token of ChatGPT is valid.
	Lifetime time.Duration
	// Scope replaces what a login at ChatGPT allows.
	Scope string
	// Claims changes the ID token of a login at ChatGPT.
	Claims func(map[string]any)
	// Forge signs ID tokens with a key of someone else.
	Forge bool
	// Broken makes the login server fail.
	Broken bool

	t   testing.TB
	key *rsa.PrivateKey

	mu      sync.Mutex
	answers []Answer
	inputs  [][]string // the items of each request
	raw     []string
	codes   map[string]url.Values // logins that are not finished
	tokens  map[string]bool       // valid access tokens
	refresh map[string]string     // valid refresh tokens, with their client
	logins  []url.Values
	renewed int
	clients int
	secrets []string
}

// NewResponses starts the server.
func NewResponses(t testing.TB, kind Kind) *Responses {
	s := &Responses{Kind: kind, t: t, Account: "person@example.test", Lifetime: time.Hour,
		codes: map[string]url.Values{}, tokens: map[string]bool{Key: kind != ChatGPT}, refresh: map[string]string{}}
	mux := http.NewServeMux()
	base := "/v1"
	switch kind {
	case ChatGPT:
		var err error
		if s.key, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			t.Fatal(err)
		}
		mux.HandleFunc("GET /api/accounts/authorize", s.authorizeChatGPT)
		mux.HandleFunc("POST /api/accounts/oauth/token", s.token)
		mux.HandleFunc("POST /revoke", s.revoke)
		mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
			reply(w, http.StatusOK, map[string]any{"revocation_endpoint": s.URL + "/revoke"})
		})
		mux.HandleFunc("GET /.well-known/jwks.json", func(w http.ResponseWriter, _ *http.Request) {
			reply(w, http.StatusOK, map[string]any{"keys": []any{map[string]any{"kty": "RSA", "use": "sig", "kid": "k1", "alg": "RS256",
				"n": b64(s.key.N.Bytes()), "e": b64(big.NewInt(int64(s.key.E)).Bytes())}}})
		})
	case OpenRouter:
		base = "/api/v1"
		mux.HandleFunc("GET /auth", s.authorizeOpenRouter)
		mux.HandleFunc("POST /api/v1/auth/keys", s.exchangeOpenRouter)
		mux.HandleFunc("GET /api/v1/key", func(w http.ResponseWriter, r *http.Request) {
			if s.authorized(w, r) {
				reply(w, http.StatusOK, map[string]any{"data": map[string]any{"label": "Bichon Test"}})
			}
		})
	}
	mux.HandleFunc("GET "+base+"/models", s.models)
	mux.HandleFunc("POST "+base+"/responses", s.responses)
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// Say sets the next answers.
func (s *Responses) Say(answers ...Answer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answers = append(s.answers, answers...)
}

// Inputs returns the items of each request so far.
func (s *Responses) Inputs() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.inputs)
}

// Sent returns everything that was sent to get an answer, as text.
func (s *Responses) Sent() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.raw, "\n")
}

// Logins returns the parameters of the login pages that were opened.
func (s *Responses) Logins() []url.Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.logins)
}

// Renewed is how many tokens were renewed.
func (s *Responses) Renewed() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.renewed
}

// LoggedIn is how many logins could be renewed.
func (s *Responses) LoggedIn() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.refresh)
}

// EndLogins ends all logins, as a person can do at ChatGPT.
func (s *Responses) EndLogins() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refresh = map[string]string{}
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Retry-After", "0")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (s *Responses) refuse(w http.ResponseWriter, status int, code any, message string) {
	reply(w, status, map[string]any{"error": map[string]any{"code": code, "message": message}})
}

func (s *Responses) authorized(w http.ResponseWriter, r *http.Request) bool {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	s.mu.Lock()
	ok := s.tokens[token]
	s.mu.Unlock()
	if !ok {
		s.refuse(w, http.StatusUnauthorized, "invalid_api_key", "Incorrect API key provided: "+token)
	}
	return ok
}

func (s *Responses) models(w http.ResponseWriter, r *http.Request) {
	if s.Kind != OpenRouter && !s.authorized(w, r) { // everyone may see the list of OpenRouter
		return
	}
	var out map[string]any
	switch s.Kind {
	case OpenAI:
		data := []any{}
		for i, id := range []string{"text-embedding-3-large", "gpt-5.4-mini", "gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.2-sol-2026-11-03", "gpt-realtime-2.1", "gpt-image-2.6-flare", "gpt-5.4"} {
			data = append(data, map[string]any{"id": id, "object": "model", "created": 1790000000 - i})
		}
		out = map[string]any{"object": "list", "data": data}
	case ChatGPT:
		out = map[string]any{"models": []any{
			map[string]any{"slug": "gpt-6.3-astra", "display_name": "GPT-6.3 Astra", "visibility": "list"},
			map[string]any{"slug": "internal", "display_name": "Internal", "visibility": "hide"},
			map[string]any{"slug": "gpt-6.2-sol", "display_name": "GPT-6.2 Sol", "visibility": "list"}}}
	case OpenRouter:
		model := func(id, name string, endpoints ...string) any {
			return map[string]any{"id": id, "name": name, "endpoints": endpoints}
		}
		out = map[string]any{"data": []any{model("x/zeta", "X: Zeta", "/api/v1/responses"), model("anthropic/claude-opus-5.6", "Anthropic: Claude Opus 5.6", "/api/v1/responses"),
			model("x/zeta:batch", "X: Zeta (batch)", "/api/v1/batches"), model("x/speech", "X: Speech", "/api/v1/audio"), model("a/alpha", "A: Alpha", "/api/v1/responses")}}
	}
	reply(w, http.StatusOK, out)
}

func (s *Responses) responses(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	body, err := io.ReadAll(r.Body)
	var in map[string]json.RawMessage
	if err == nil {
		err = json.Unmarshal(body, &in)
	}
	var raw []json.RawMessage
	if err == nil {
		err = json.Unmarshal(in["input"], &raw)
	}
	if err != nil {
		s.t.Errorf("%s got a request it cannot read: %v", s.Kind, err)
		s.refuse(w, http.StatusBadRequest, "invalid_request_error", "unreadable")
		return
	}
	items := make([]string, len(raw))
	for i, item := range raw {
		items[i] = string(item)
	}
	s.mu.Lock()
	problem := s.check(in, items)
	s.inputs, s.raw = append(s.inputs, items), append(s.raw, string(body))
	if problem == "" && len(s.answers) == 0 {
		problem = "it was asked more often than expected"
	}
	if problem != "" {
		s.mu.Unlock()
		s.t.Errorf("%s would refuse this request: %s", s.Kind, problem)
		s.refuse(w, http.StatusBadRequest, "invalid_request_error", problem)
		return
	}
	a := s.answers[0]
	s.answers = s.answers[1:]
	n := len(s.inputs)
	s.mu.Unlock()
	switch {
	case a.Status != 0 && a.Code == "detail": // the gate in front of the API
		reply(w, a.Status, map[string]any{"detail": a.Error})
	case a.Status != 0:
		s.refuse(w, a.Status, a.Code, a.Error)
	default:
		s.stream(w, r, n, a)
	}
}

// check applies the rules of the API that a wrong request breaks.
func (s *Responses) check(in map[string]json.RawMessage, items []string) string {
	for k := range in {
		if !slices.Contains([]string{"model", "instructions", "input", "tools", "store", "stream"}, k) {
			return "unsupported field " + k
		}
	}
	if string(in["store"]) != "false" || string(in["stream"]) != "true" {
		return "store must be false and stream true"
	}
	var tools []struct {
		Type  string `json:"type"`
		Name  string `json:"name"`
		Tools []any  `json:"tools"`
	}
	if err := json.Unmarshal(in["tools"], &tools); err != nil || len(tools) == 0 {
		return "no tools"
	}
	if grouped := tools[0].Type == "namespace" && len(tools[0].Tools) > 0; grouped != (s.Kind == ChatGPT) {
		return "tools have the wrong form: " + string(in["tools"])
	}
	open := map[string]bool{}
	for _, item := range items {
		var i struct {
			Type, Role, ID, Status string
			CallID                 string `json:"call_id"`
		}
		if json.Unmarshal([]byte(item), &i) != nil {
			return "unreadable item"
		}
		switch {
		case i.Type == "function_call":
			open[i.CallID] = true
		case i.Type == "function_call_output":
			if !open[i.CallID] {
				return "a result without its call"
			}
			delete(open, i.CallID)
		case i.Type == "message" && i.Role == "user" && len(open) > 0:
			return "a call without its result"
		case i.Type == "message" && i.Role == "assistant" && s.Kind == OpenRouter && (i.ID == "" || i.Status == ""):
			return "an answer without id and status"
		}
	}
	if len(open) > 0 {
		return "a call without its result"
	}
	for i := len(s.inputs) - 1; i >= 0; i-- { // the last request of the same conversation
		if before := s.inputs[i]; before[0] == items[0] {
			if len(before) > len(items) || !slices.Equal(before, items[:len(before)]) {
				return "the conversation has changed"
			}
			break
		}
	}
	return ""
}

func (s *Responses) stream(w http.ResponseWriter, r *http.Request, n int, a Answer) {
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(kind string, v map[string]any) {
		v["type"] = kind
		b, _ := json.Marshal(v)
		_, _ = fmt.Fprintf(w, ": KEEP ALIVE\n\nevent: %s\ndata: %s\n\n", kind, b)
		w.(http.Flusher).Flush()
	}
	send("response.created", map[string]any{"response": map[string]any{"status": "in_progress", "output": []any{}}})
	output := []any{}
	for i, b := range a.Blocks {
		var item map[string]any
		switch {
		case b.Tool != "":
			item = map[string]any{"type": "function_call", "id": fmt.Sprintf("fc_%d_%d", n, i), "call_id": b.ID, "name": b.Tool, "arguments": b.Args, "status": "completed"}
			if s.Kind == ChatGPT {
				item["namespace"] = "bichon"
			}
			send("response.function_call_arguments.delta", map[string]any{"output_index": i, "delta": b.Args})
		case b.Thinking:
			item = map[string]any{"type": "reasoning", "id": fmt.Sprintf("rs_%d_%d", n, i), "summary": []any{}, "encrypted_content": fmt.Sprintf("sealed<%d-%d>", n, i)}
		default:
			part, kind := map[string]any{"type": "output_text", "text": b.Text, "annotations": []any{}}, "response.output_text.delta"
			if a.Stop == "refusal" {
				part, kind = map[string]any{"type": "refusal", "refusal": b.Text}, "response.refusal.delta"
			}
			item = map[string]any{"type": "message", "id": fmt.Sprintf("msg_%d_%d", n, i), "role": "assistant", "status": "completed", "content": []any{part}}
			for _, d := range []string{b.Text[:len(b.Text)/2], b.Text[len(b.Text)/2:]} {
				send(kind, map[string]any{"output_index": i, "delta": d})
			}
		}
		send("response.output_item.done", map[string]any{"output_index": i, "item": item})
		output = append(output, item)
	}
	if a.Wait != nil {
		select {
		case <-a.Wait:
		case <-r.Context().Done():
			return
		}
	}
	if s.Kind == ChatGPT {
		output = []any{}
	}
	end := func(status string, more map[string]any) {
		more["status"], more["output"] = status, output
		send("response."+status, map[string]any{"response": more})
	}
	switch {
	case a.Error != "" && a.Stop == "error":
		send("error", map[string]any{"code": a.Code, "message": a.Error})
	case a.Error != "":
		end("failed", map[string]any{"error": map[string]any{"code": a.Code, "message": a.Error}})
	case a.Stop == "broken":
	case a.Stop == "max_output_tokens" || a.Stop == "content_filter":
		end("incomplete", map[string]any{"incomplete_details": map[string]any{"reason": a.Stop}})
	default:
		end("completed", map[string]any{"error": nil, "incomplete_details": nil})
		if s.Kind == OpenRouter {
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		}
	}
}

// --- logins -------------------------------------------------------------

// next makes a code or token.
func (s *Responses) next(prefix string) string {
	v := fmt.Sprintf("%s-%s-%d", prefix, s.Kind, len(s.secrets))
	s.secrets = append(s.secrets, v)
	return v
}

// Secrets returns all codes and tokens so far.
func (s *Responses) Secrets() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.secrets)
}

// leadBack ends a login page, as if the person had agreed at once.
func (s *Responses) leadBack(w http.ResponseWriter, r *http.Request, callback string, q, answer url.Values) {
	u, err := url.Parse(callback)
	if err != nil || q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 || len(q.Get("state")) < 20 {
		s.t.Errorf("%s would refuse this login: %v", s.Kind, q)
		http.Error(w, "bad login", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.logins = append(s.logins, q)
	if s.Deny {
		answer = url.Values{"error": {"access_denied"}, "state": {q.Get("state")}}
	} else {
		code := s.next("code")
		s.codes[code] = q
		answer.Set("code", code)
		answer.Set("state", q.Get("state"))
	}
	s.mu.Unlock()
	u.RawQuery = answer.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound) //nolint:gosec // a test server
}

func (s *Responses) authorizeOpenRouter(w http.ResponseWriter, r *http.Request) {
	s.leadBack(w, r, r.URL.Query().Get("callback_url"), r.URL.Query(), url.Values{})
}

// redeem checks the proof that a code is used by who started the login.
func (s *Responses) redeem(code, verifier string) (url.Values, bool) {
	q, ok := s.codes[code]
	delete(s.codes, code)
	sum := sha256.Sum256([]byte(verifier))
	return q, ok && b64(sum[:]) == q.Get("code_challenge")
}

func (s *Responses) exchangeOpenRouter(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code     string `json:"code"`
		Verifier string `json:"code_verifier"`
		Method   string `json:"code_challenge_method"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Broken {
		s.refuse(w, http.StatusInternalServerError, 500, "broken "+in.Code)
		return
	}
	if _, ok := s.redeem(in.Code, in.Verifier); !ok || in.Method != "S256" {
		s.refuse(w, http.StatusForbidden, 403, "Invalid code "+in.Code)
		return
	}
	key := s.next("sk-or-v1")
	s.tokens[key] = true
	reply(w, http.StatusOK, map[string]any{"key": key, "user_id": "user_1"})
}

func (s *Responses) authorizeChatGPT(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	first := q.Get("client_id") == "dynamic_agent_client"
	callback, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || callback.Hostname() != "127.0.0.1" || callback.Scheme != "http" || !strings.HasPrefix(q.Get("ext_agent_host_id"), "urn:uuid:") ||
		first != (q.Get("agent_name_hint") != "") || q.Get("nonce") == "" || q.Get("response_type") != "code" || q.Get("resource") == "" ||
		!strings.Contains(q.Get("scope"), "chatgpt.tokens.use.direct") {
		s.t.Errorf("chatgpt would refuse this login: %v", q)
		http.Error(w, "bad login", http.StatusBadRequest)
		return
	}
	answer := url.Values{}
	if first {
		s.mu.Lock()
		s.clients++
		q.Set("client_id", fmt.Sprintf("oaiapp_%d", s.clients))
		s.mu.Unlock()
		answer.Set("client_id", q.Get("client_id"))
	}
	s.leadBack(w, r, q.Get("redirect_uri"), q, answer)
}

func (s *Responses) token(w http.ResponseWriter, r *http.Request) {
	oauth := func(status int, code string) { reply(w, status, map[string]any{"error": code}) }
	_ = r.ParseForm()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Broken {
		oauth(http.StatusServiceUnavailable, "temporarily_unavailable")
		return
	}
	client := r.PostForm.Get("client_id")
	out := map[string]any{"token_type": "Bearer", "expires_in": int(s.Lifetime.Seconds())}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		q, ok := s.redeem(r.PostForm.Get("code"), r.PostForm.Get("code_verifier"))
		if !ok || q.Get("client_id") != client || q.Get("redirect_uri") != r.PostForm.Get("redirect_uri") || r.PostForm.Get("resource") == "" {
			oauth(http.StatusBadRequest, "invalid_grant")
			return
		}
		claims := map[string]any{"iss": s.URL, "aud": client, "sub": "user-" + s.Account, "email": s.Account, "nonce": q.Get("nonce"),
			"exp": time.Now().Add(time.Hour).Unix()}
		if s.Claims != nil {
			s.Claims(claims)
		}
		out["id_token"] = s.sign(claims)
		out["scope"] = q.Get("scope")
		if s.Scope != "" {
			out["scope"] = s.Scope
		}
	case "refresh_token":
		old := r.PostForm.Get("refresh_token")
		if s.refresh[old] != client || r.PostForm.Has("scope") {
			oauth(http.StatusBadRequest, "refresh_token_reused")
			return
		}
		delete(s.refresh, old)
		s.renewed++
	default:
		oauth(http.StatusBadRequest, "unsupported_grant_type")
		return
	}
	access, refresh := s.next("access"), s.next("refresh")
	s.tokens = map[string]bool{access: true} // so that a test notices the use of an old one
	s.refresh[refresh] = client
	out["access_token"], out["refresh_token"] = access, refresh
	reply(w, http.StatusOK, out)
}

func (s *Responses) sign(claims map[string]any) string {
	head, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": "k1", "typ": "JWT"})
	body, _ := json.Marshal(claims)
	text := b64(head) + "." + b64(body)
	sum := sha256.Sum256([]byte(text))
	key := s.key
	if s.Forge {
		key, _ = rsa.GenerateKey(rand.Reader, 2048)
	}
	signature, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, sum[:])
	if err != nil {
		s.t.Error(err)
	}
	return text + "." + b64(signature)
}

func (s *Responses) revoke(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Broken {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	delete(s.refresh, r.PostForm.Get("token"))
}
