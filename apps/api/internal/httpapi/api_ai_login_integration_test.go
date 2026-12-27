package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/ai/aitest"
	"github.com/williamthadd/api-auto-test/apps/api/internal/aichat"
	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

const webOrigin = "http://localhost:5173"

func (c *chatAPI) startLogin(user string, p domain.AIProvider, origin, body string) resp {
	c.t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/ai/connections/"+string(p)+"/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User", user)
	if origin != "" {
		req.Header.Set("Origin", origin)
		req.Host = strings.TrimPrefix(strings.TrimPrefix(origin, "http://"), "https://")
	}
	return c.send(req)
}

func (c *chatAPI) loginURL(user string, p domain.AIProvider) string {
	c.t.Helper()
	var out struct{ URL string }
	c.startLogin(user, p, webOrigin, `{}`).expect(http.StatusOK).decode(&out)
	return out.URL
}

// visit opens a login page as a browser does, and returns where it leads back to.
func (c *chatAPI) visit(page string) *url.URL {
	c.t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := client.Get(page) //nolint:noctx // a test server
	if err != nil {
		c.t.Fatal(err)
	}
	_ = r.Body.Close()
	to, err := r.Location()
	if err != nil {
		c.t.Fatalf("status %d: %v", r.StatusCode, err)
	}
	return to
}

// comeBack opens the page a login leads back to. The browser is not logged in there.
func (c *chatAPI) comeBack(to *url.URL) *httptest.ResponseRecorder {
	c.t.Helper()
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, to.RequestURI(), nil))
	c.mu.Lock()
	c.bodies = append(c.bodies, rec.Body.String())
	c.mu.Unlock()
	return rec
}

func (c *chatAPI) logIn(user string, p domain.AIProvider) {
	c.t.Helper()
	if r := c.comeBack(c.visit(c.loginURL(user, p))); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "<h1>Connected</h1>") {
		c.t.Fatalf("login: %d %s", r.Code, r.Body)
	}
}

func (c *chatAPI) provider(user string, p domain.AIProvider) aichat.Provider {
	c.t.Helper()
	for _, x := range get[struct{ Items []aichat.Provider }](c.testAPI, user, "/ai/providers").Items {
		if x.ID == p {
			return x
		}
	}
	c.t.Fatalf("no provider %s", p)
	return aichat.Provider{}
}

func (c *chatAPI) assertHidden(secrets []string) {
	c.t.Helper()
	c.mu.Lock()
	all := strings.Join(c.bodies, "\n") + c.log.String()
	c.mu.Unlock()
	if len(secrets) == 0 {
		c.t.Error("no secrets to look for")
	}
	for _, s := range secrets {
		if strings.Contains(all, s) {
			c.t.Errorf("a response or the log has %s", s)
		}
		for _, q := range []string{"SELECT COUNT(*) FROM ai_connections WHERE INSTR(ciphertext, ?) > 0", "SELECT COUNT(*) FROM audit_logs WHERE INSTR(meta, ?) > 0"} {
			var n int
			if err := c.db.QueryRowContext(context.Background(), q, s).Scan(&n); err != nil || n != 0 {
				c.t.Errorf("%s: %d, %v", q, n, err)
			}
		}
	}
}

func TestAILogin(t *testing.T) {
	t.Parallel()
	chatgpt := aitest.NewResponses(t, aitest.ChatGPT)
	c := newChatAPI(t, chatgpt)
	if p := c.provider("alice", domain.AIChatGPT); p.Connection != nil || p.Login != nil || p.Account != "" || len(p.Methods) != 1 || p.Methods[0] != domain.AIMethodLogin {
		t.Fatalf("provider = %+v", p)
	}
	c.do("alice", http.MethodPut, "/ai/connections/chatgpt", map[string]string{"key": aitest.Key}).expect(http.StatusBadRequest)
	for _, origin := range []string{"", "https://bichon.example.test", "http://192.168.1.5:5173"} { // a tunnel, another computer
		if r := c.startLogin("alice", domain.AIChatGPT, origin, `{}`); r.Code != http.StatusConflict && r.Code != http.StatusForbidden {
			t.Errorf("origin %q: %d %s", origin, r.Code, r.Body)
		}
	}

	page := c.loginURL("alice", domain.AIChatGPT)
	if p := c.provider("alice", domain.AIChatGPT); p.Login == nil || !p.Login.Waiting {
		t.Errorf("login = %+v", p.Login)
	}
	if p := c.provider("bob", domain.AIChatGPT); p.Login != nil {
		t.Errorf("bob sees the login of alice: %+v", p.Login)
	}
	to := c.visit(page)
	if to.Host != "127.0.0.1:5173" || to.Path != "/api/v1/ai/login/callback/chatgpt" {
		t.Errorf("it leads back to %s", to)
	}
	wrong := *to
	q := wrong.Query()
	q.Set("state", strings.Repeat("a", 43))
	wrong.RawQuery = q.Encode()
	for _, u := range []*url.URL{&wrong, {Path: to.Path}, {Path: to.Path, RawQuery: "state=&code=x"}, {Path: "/api/v1/ai/login/callback/claude", RawQuery: to.RawQuery}} {
		if r := c.comeBack(u); r.Code != http.StatusBadRequest || strings.Contains(r.Body.String(), "<h1>Connected") {
			t.Errorf("%s: %d %s", u, r.Code, r.Body)
		}
	}
	r := c.comeBack(to)
	if r.Code != http.StatusOK || !strings.HasPrefix(r.Header().Get("Content-Type"), "text/html") || !strings.Contains(r.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("answer = %d %v %s", r.Code, r.Header(), r.Body)
	}
	if again := c.comeBack(to); again.Code != http.StatusBadRequest {
		t.Errorf("the same answer worked twice: %s", again.Body)
	}
	p := c.provider("alice", domain.AIChatGPT)
	if p.Connection == nil || p.Connection.Method != domain.AIMethodLogin || p.Connection.Account != chatgpt.Account || p.Login != nil {
		t.Errorf("provider = %+v", p)
	}
	if c.provider("bob", domain.AIChatGPT).Connection != nil {
		t.Error("bob is connected too")
	}

	// Logging out ends the login at ChatGPT, but the next one is not a new registration.
	var out struct{ LoggedOut bool }
	c.do("alice", http.MethodDelete, "/ai/connections/chatgpt", nil).expect(http.StatusOK).decode(&out)
	if !out.LoggedOut || chatgpt.LoggedIn() != 0 {
		t.Errorf("logged out = %v, %d logins", out.LoggedOut, chatgpt.LoggedIn())
	}
	if p = c.provider("alice", domain.AIChatGPT); p.Connection != nil || p.Account != chatgpt.Account {
		t.Errorf("after logging out = %+v", p)
	}
	c.logIn("alice", domain.AIChatGPT)
	chatgpt.Broken = true
	c.do("alice", http.MethodDelete, "/ai/connections/chatgpt", nil).expect(http.StatusOK).decode(&out)
	if out.LoggedOut {
		t.Error("the app claims that it has logged out at ChatGPT")
	}
	chatgpt.Broken, chatgpt.Account = false, "other@example.test"
	var other struct{ URL string }
	c.startLogin("alice", domain.AIChatGPT, "http://127.0.0.1:5173", `{"otherAccount":true}`).expect(http.StatusOK).decode(&other)
	c.comeBack(c.visit(other.URL))
	if p = c.provider("alice", domain.AIChatGPT); p.Connection == nil || p.Connection.Account != "other@example.test" {
		t.Errorf("other account = %+v", p)
	}
	logins := chatgpt.Logins()
	if len(logins) != 3 || logins[1].Get("client_id") != "oaiapp_1" || logins[2].Get("client_id") != "oaiapp_2" ||
		logins[0].Get("ext_agent_host_id") != logins[2].Get("ext_agent_host_id") || logins[0].Get("state") == logins[1].Get("state") {
		t.Errorf("logins = %v", logins)
	}
	c.assertHidden(chatgpt.Secrets())
}

func TestAILoginProblems(t *testing.T) {
	t.Parallel()
	chatgpt := aitest.NewResponses(t, aitest.ChatGPT)
	c := newChatAPI(t, chatgpt)
	chatgpt.Deny = true
	r := c.comeBack(c.visit(c.loginURL("alice", domain.AIChatGPT)))
	if p := c.provider("alice", domain.AIChatGPT); r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), "canceled") ||
		p.Login == nil || p.Login.Waiting || !strings.Contains(p.Login.Problem, "canceled") {
		t.Errorf("canceled: %s, %+v", r.Body, p.Login)
	}
	chatgpt.Deny = false

	// Starting again makes the first page useless, and so does Cancel.
	first := c.visit(c.loginURL("alice", domain.AIChatGPT))
	second := c.visit(c.loginURL("alice", domain.AIChatGPT))
	if r = c.comeBack(first); r.Code != http.StatusBadRequest {
		t.Errorf("an old login worked: %s", r.Body)
	}
	c.do("bob", http.MethodDelete, "/ai/connections/chatgpt/login", nil).expect(http.StatusNoContent)
	if p := c.provider("alice", domain.AIChatGPT); p.Login == nil || !p.Login.Waiting {
		t.Errorf("bob canceled the login of alice: %+v", p.Login)
	}
	c.do("alice", http.MethodDelete, "/ai/connections/chatgpt/login", nil).expect(http.StatusNoContent)
	if r = c.comeBack(second); r.Code != http.StatusBadRequest || c.provider("alice", domain.AIChatGPT).Login != nil {
		t.Errorf("a canceled login worked: %s", r.Body)
	}
}

func TestAILoginRenewed(t *testing.T) {
	t.Parallel()
	chatgpt := aitest.NewResponses(t, aitest.ChatGPT)
	c := newChatAPI(t, chatgpt)
	chatgpt.Lifetime = 2 * time.Minute // so it has to be renewed before each use
	c.logIn("alice", domain.AIChatGPT)
	since := c.provider("alice", domain.AIChatGPT).Connection.ConnectedAt
	chatgpt.Lifetime = time.Hour

	// Several at once: each refresh token works only one time.
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			c.do("alice", http.MethodGet, "/ai/connections/chatgpt/models", nil).expect(http.StatusOK)
		})
	}
	wg.Wait()
	if n := chatgpt.Renewed(); n != 1 {
		t.Errorf("renewed %d times", n)
	}
	if now := c.provider("alice", domain.AIChatGPT).Connection; now == nil || !now.ConnectedAt.Equal(since) {
		t.Errorf("connection = %+v, since %v", now, since)
	}
	c.assertHidden(chatgpt.Secrets())

	// While the login server has a problem, the token is used as long as it is valid.
	chatgpt.Lifetime = 2 * time.Minute
	c.logIn("alice", domain.AIChatGPT)
	chatgpt.Broken = true
	c.do("alice", http.MethodGet, "/ai/connections/chatgpt/models", nil).expect(http.StatusOK)
	chatgpt.Broken = false

	// The person has ended the login at ChatGPT.
	chatgpt.EndLogins()
	if r := c.do("alice", http.MethodGet, "/ai/connections/chatgpt/models", nil).expect(http.StatusBadGateway); !strings.Contains(string(r.Body), "ai_key_rejected") {
		t.Errorf("ended login: %s", r.Body)
	}
	if p := c.provider("alice", domain.AIChatGPT); p.Connection != nil || p.Account == "" {
		t.Errorf("ended login: %+v", p)
	}
}

// Each provider works through the whole chat: tools, results, a delete that waits,
// and a history that only grows (the servers check that).
func TestAIChatWithEveryProvider(t *testing.T) {
	t.Parallel()
	for _, kind := range []aitest.Kind{aitest.OpenAI, aitest.ChatGPT, aitest.OpenRouter} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			srv := aitest.NewResponses(t, kind)
			c := newChatAPI(t, srv)
			p := domain.AIProvider(kind)
			if kind == aitest.OpenAI {
				c.do("alice", http.MethodPut, "/ai/connections/openai", map[string]string{"key": aitest.Key}).expect(http.StatusNoContent)
			} else {
				c.logIn("alice", p)
			}
			r := c.addRequest("old")
			chat := create[aichat.Chat](c.testAPI, "alice", c.base+"/ai-chats", map[string]string{"provider": string(p), "model": "m", "title": "Hi"})
			srv.Say(aitest.Answer{Blocks: []aitest.Block{{Thinking: true}, {Text: "I look."}, {Tool: "list_requests", ID: "c1"}, {Tool: "create_collection", ID: "c2", Args: `{"name":"Users"}`}}},
				aitest.Answer{Blocks: []aitest.Block{deleteCall("c3", r)}})
			stream := c.say(chat.ID, "Tidy up")
			if ask := stream[len(stream)-2].Confirm; ask == nil || ask.Items[0].Name != "old" {
				t.Fatalf("stream = %+v", stream)
			}
			if names := c.requestNames(); len(names) != 1 {
				t.Errorf("deleted without asking: %v", names)
			}
			srv.Say(text("Gone."))
			c.finished(c.decide(chat.ID, "c3", true))
			if names := c.requestNames(); len(names) != 0 {
				t.Errorf("requests = %v", names)
			}
			srv.Say(aitest.Answer{Blocks: []aitest.Block{{Text: "It is"}}, Stop: "broken"}, text("Fine."))
			c.say(chat.ID, "Is it gone?")
			c.say(chat.ID, "Is it?")
			got := c.chat(chat.ID)
			if last := got.Entries[len(got.Entries)-1]; last.Text != "Fine." || last.Stop != "" {
				t.Errorf("last entry = %+v", last)
			}
			if in := srv.Inputs(); !strings.Contains(strings.Join(in[len(in)-1], "\n"), "It is") {
				t.Errorf("what was cut off is not in the history: %v", in[len(in)-1])
			}
			secrets := srv.Secrets()
			if kind == aitest.OpenAI {
				secrets = []string{aitest.Key}
			}
			c.assertHidden(secrets)
			for _, s := range secrets {
				if strings.Contains(srv.Sent(), s) {
					t.Errorf("a request has the credential in its body: %s", s)
				}
			}
			var method string
			if err := c.db.QueryRowContext(t.Context(), "SELECT JSON_UNQUOTE(JSON_EXTRACT(meta, '$.method')) FROM audit_logs WHERE action = 'ai.connection.save'").Scan(&method); err != nil ||
				method != map[bool]string{true: "key", false: "login"}[kind == aitest.OpenAI] {
				t.Errorf("audit: %q, %v", method, err)
			}
		})
	}
}

func TestAILoginDisconnectedWhileWorking(t *testing.T) {
	t.Parallel()
	srv := aitest.NewResponses(t, aitest.OpenRouter)
	c := newChatAPI(t, srv)
	c.logIn("alice", domain.AIOpenRouter)
	chat := create[aichat.Chat](c.testAPI, "alice", c.base+"/ai-chats", map[string]string{"provider": "openrouter", "model": "m"})
	wait := make(chan struct{})
	srv.Say(aitest.Answer{Blocks: []aitest.Block{{Tool: "list_requests", ID: "c1"}}, Wait: wait})
	go func() {
		for len(srv.Inputs()) == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		c.do("alice", http.MethodDelete, "/ai/connections/openrouter", nil).expect(http.StatusOK)
		close(wait)
	}()
	c.say(chat.ID, "Go")
	got := c.chat(chat.ID)
	if last := got.Entries[len(got.Entries)-1]; last.Stop != domain.AIStopError || !strings.Contains(last.Problem, "disconnected") {
		t.Errorf("last entry = %+v", last)
	}
	c.do("alice", http.MethodPost, fmt.Sprintf("%s/ai-chats/%d/messages", c.base, chat.ID), map[string]string{"text": "more"}).expect(http.StatusConflict)
}
