package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/ai"
	"github.com/williamthadd/api-auto-test/apps/api/internal/ai/aitest"
	"github.com/williamthadd/api-auto-test/apps/api/internal/aichat"
	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/mcpserver"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
)

// syncBuffer collects log lines of several goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// chatAPI is the API with an AI chat that talks to a fake provider.
type chatAPI struct {
	*testAPI
	claude *aitest.Claude
	engine *aichat.Engine
	log    *syncBuffer
	base   string // of alice's workspace
	wsID   uint64
}

func newChatAPI(t *testing.T, others ...*aitest.Responses) *chatAPI {
	t.Helper()
	c := &chatAPI{claude: aitest.NewClaude(t), log: &syncBuffer{}}
	clients := map[domain.AIProvider]ai.Client{domain.AIClaude: ai.NewAnthropic(c.claude.URL)}
	for _, o := range others {
		switch o.Kind {
		case aitest.OpenAI:
			clients[domain.AIOpenAI] = ai.NewOpenAI(o.URL)
		case aitest.ChatGPT:
			clients[domain.AIChatGPT] = ai.NewChatGPT(o.URL)
		case aitest.OpenRouter:
			clients[domain.AIOpenRouter] = ai.NewOpenRouter(o.URL)
		}
	}
	c.testAPI = newTestAPI(t, func(d *Deps) {
		d.Logger = slog.New(slog.NewTextHandler(c.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
		c.engine = aichat.New(d.Service, mcpserver.NewLocal(d.Service, d.Logger), clients, d.Logger)
		d.Chat = c.engine
	})
	c.wsID, c.base = c.workspace("alice", "A")
	return c
}

func (c *chatAPI) connect() {
	c.t.Helper()
	c.do("alice", http.MethodPut, "/ai/connections/claude", map[string]string{"key": aitest.Key}).expect(http.StatusNoContent)
}

func (c *chatAPI) newChat(title string) aichat.Chat {
	c.t.Helper()
	return create[aichat.Chat](c.testAPI, "alice", c.base+"/ai-chats", map[string]string{"provider": "claude", "model": "claude-opus-5-6", "title": title})
}

func (c *chatAPI) chat(id uint64) aichat.Chat {
	c.t.Helper()
	return get[aichat.Chat](c.testAPI, "alice", fmt.Sprintf("%s/ai-chats/%d", c.base, id))
}

type streamed struct {
	aichat.Event
	Done  bool
	Error string
}

func events(t *testing.T, body string) []streamed {
	t.Helper()
	var out []streamed
	for line := range strings.Lines(body) {
		var e streamed
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		out = append(out, e)
	}
	return out
}

// say sends a message and returns what was streamed.
func (c *chatAPI) say(id uint64, text string) []streamed {
	c.t.Helper()
	return c.finished(c.do("alice", http.MethodPost, fmt.Sprintf("%s/ai-chats/%d/messages", c.base, id), map[string]string{"text": text}))
}

func (c *chatAPI) decide(id uint64, callID string, approve bool) resp {
	c.t.Helper()
	return c.do("alice", http.MethodPost, fmt.Sprintf("%s/ai-chats/%d/decision", c.base, id), map[string]any{"callId": callID, "approve": approve})
}

func (c *chatAPI) finished(r resp) []streamed {
	c.t.Helper()
	out := events(c.t, string(r.expect(http.StatusOK).Body))
	if last := out[len(out)-1]; !last.Done || last.Error != "" {
		c.t.Fatalf("the stream ended with %+v", last)
	}
	return out
}

func (c *chatAPI) requestNames() []string {
	c.t.Helper()
	names := []string{}
	for _, r := range get[domain.CollectionTree](c.testAPI, "alice", c.base+"/collections").Requests {
		names = append(names, r.Name)
	}
	slices.Sort(names)
	return names
}

func (c *chatAPI) addRequest(name string) domain.Request {
	c.t.Helper()
	col := create[domain.Collection](c.testAPI, "alice", c.base+"/collections", map[string]any{"name": "C " + name})
	return create[domain.Request](c.testAPI, "alice", c.base+"/requests", map[string]any{"collectionId": col.ID, "name": name,
		"protocol": "rest", "method": "GET", "url": "https://example.test/" + name, "bodyType": "none"})
}

func userID(api *testAPI, user string) uint64 {
	api.t.Helper()
	return get[struct{ User domain.User }](api, user, "/me").User.ID
}

func text(s string) aitest.Answer { return aitest.Answer{Blocks: []aitest.Block{{Text: s}}} }

func use(id, tool, args string) aitest.Answer {
	return aitest.Answer{Blocks: []aitest.Block{{Tool: tool, ID: id, Args: args}}}
}

func deleteCall(id string, r domain.Request) aitest.Block {
	return aitest.Block{Tool: "delete_requests", ID: id, Args: fmt.Sprintf(`{"requests":[{"id":%d,"name":%q}]}`, r.ID, r.Name)}
}

func TestAIConnections(t *testing.T) {
	t.Parallel()
	c := newChatAPI(t)
	type providers struct{ Items []aichat.Provider }
	if p := get[providers](c.testAPI, "alice", "/ai/providers").Items; len(p) != 1 || p[0].ID != domain.AIClaude || p[0].Connection != nil {
		t.Fatalf("providers = %+v", p)
	}
	c.do("alice", http.MethodGet, "/ai/connections/claude/models", nil).expect(http.StatusConflict)
	c.do("alice", http.MethodPost, c.base+"/ai-chats", map[string]string{"provider": "claude", "model": "claude-opus-5-6"}).expect(http.StatusConflict)
	for _, key := range []string{"", "two words", "sk-wrong-0123456789", strings.Repeat("k", 1001)} {
		r := c.do("alice", http.MethodPut, "/ai/connections/claude", map[string]string{"key": key}).expect(http.StatusBadRequest)
		if names := r.fieldNames(); !slices.Equal(names, []string{"key"}) || key != "" && strings.Contains(string(r.Body), key) {
			t.Errorf("key %q: %s", key, r.Body)
		}
	}
	c.do("alice", http.MethodPut, "/ai/connections/gemini", map[string]string{"key": aitest.Key}).expect(http.StatusNotFound)

	c.connect()
	c.connect() // replaces the first one
	p := get[providers](c.testAPI, "alice", "/ai/providers").Items
	if con := p[0].Connection; con == nil || con.Method != "key" || time.Since(con.ConnectedAt) > time.Minute {
		t.Fatalf("connection = %+v", con)
	}
	if m := get[struct{ Items []ai.Model }](c.testAPI, "alice", "/ai/connections/claude/models").Items; len(m) == 0 || m[0].ID != "claude-opus-5-6" {
		t.Errorf("models = %+v", m)
	}
	if p := get[providers](c.testAPI, "bob", "/ai/providers").Items; p[0].Connection != nil {
		t.Error("bob sees the connection of alice")
	}
	c.do("bob", http.MethodDelete, "/ai/connections/claude", nil).expect(http.StatusNotFound)
	c.do("alice", http.MethodPost, "/ai/connections/claude/login", m{}).expect(http.StatusNotFound)
	c.do("alice", http.MethodDelete, "/ai/connections/claude", nil).expect(http.StatusOK)
	c.do("alice", http.MethodDelete, "/ai/connections/claude", nil).expect(http.StatusNotFound)
	c.assertKeyHidden()
}

// assertKeyHidden looks for the key in everything that was answered, logged and stored.
func (c *chatAPI) assertKeyHidden() {
	c.t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if strings.Contains(strings.Join(c.bodies, "\n"), aitest.Key) {
		c.t.Error("a response has the key")
	}
	if strings.Contains(c.log.String(), aitest.Key) {
		c.t.Error("the log has the key")
	}
	if strings.Contains(c.claude.Sent(), aitest.Key) {
		c.t.Error("a request to the provider has the key in its body")
	}
	for _, q := range []string{"SELECT COUNT(*) FROM ai_connections WHERE INSTR(ciphertext, ?) > 0", "SELECT COUNT(*) FROM audit_logs WHERE INSTR(meta, ?) > 0",
		"SELECT COUNT(*) FROM ai_chat_entries WHERE INSTR(CONCAT(content, COALESCE(native, '')), ?) > 0"} {
		var n int
		if err := c.db.QueryRowContext(context.Background(), q, aitest.Key).Scan(&n); err != nil || n != 0 {
			c.t.Errorf("%s: %d, %v", q, n, err)
		}
	}
}

func TestAIChatCreates(t *testing.T) {
	t.Parallel()
	c := newChatAPI(t)
	c.connect()
	chat := c.newChat("  Create   a request for the users " + strings.Repeat("x", 100))
	if !strings.HasPrefix(chat.Title, "Create a request for the users xx") || len([]rune(chat.Title)) != 80 || chat.Entries == nil {
		t.Errorf("chat = %+v", chat)
	}
	c.claude.Say(
		aitest.Answer{Blocks: []aitest.Block{{Thinking: true}, {Note: "Looking around"}, {Tool: "create_collection", ID: "c1", Args: `{"name":"Users"}`}, {Tool: "list_requests", ID: "c2", Args: `{}`}}},
		text("Which one?"))
	stream := c.say(chat.ID, "Create a request for the users")
	var kinds []string
	for _, e := range stream {
		switch {
		case e.Entry != nil:
			kinds = append(kinds, string(e.Entry.Kind))
		case e.Tool != "":
			kinds = append(kinds, e.Tool)
		case e.Note != "":
			kinds = append(kinds, "note")
		case e.Text != "":
			kinds = append(kinds, "text")
		}
	}
	if want := []string{"user", "note", "assistant", "create_collection", "result", "list_requests", "result", "text", "text", "assistant"}; !slices.Equal(kinds, want) {
		t.Errorf("events = %v, want %v", kinds, want)
	}

	col := get[domain.CollectionTree](c.testAPI, "alice", c.base+"/collections").Collections[0]
	c.claude.Say(use("c3", "create_requests", fmt.Sprintf(`{"collectionId":%d,"requests":[{"name":"List users","url":"https://example.test/users"}]}`, col.ID)),
		use("c4", "create_requests", fmt.Sprintf(`{"collectionId":%d,"requests":[{"name":"Again","url":"https://example.test/users"}]}`, col.ID)),
		use("c5", "send_request", `{"id":1}`), text("Done."))
	c.do("alice", http.MethodPost, fmt.Sprintf("%s/ai-chats/%d/messages", c.base, chat.ID),
		map[string]any{"text": "GET https://example.test/users", "open": map[string]any{"type": "request", "id": 12}}).expect(http.StatusOK)
	if names := c.requestNames(); !slices.Equal(names, []string{"List users"}) {
		t.Errorf("requests = %v", names)
	}

	got := c.chat(chat.ID)
	if got.Busy || got.Confirm != nil {
		t.Errorf("chat = %+v", got.AIChat)
	}
	last := got.Entries[len(got.Entries)-1]
	if last.Text != "Done." || last.Seq != uint32(len(got.Entries)) || last.Stop != "" {
		t.Errorf("last entry = %+v", last)
	}
	var added domain.AIChatEntry
	for _, e := range got.Entries {
		if e.Tool == "create_requests" && e.Status == domain.MCPDone {
			added = e
		}
		if e.Tool == "send_request" && e.Status != domain.MCPRefused {
			t.Errorf("sent something: %+v", e)
		}
	}
	act := get[domain.MCPActivity](c.testAPI, "alice", fmt.Sprintf("%s/mcp-activities/%d", c.base, added.ActivityID))
	if act.Tool != "create_requests" || !strings.HasPrefix(act.Client, "Bichon chat") || added.Text != act.Summary {
		t.Errorf("activity = %+v, entry = %+v", act, added)
	}

	requests := c.claude.Requests()
	first := requests[0]
	if !strings.Contains(first.System[0].Text, "Bichon Test") || !strings.Contains(first.System[0].Text, "cannot send requests") || strings.Contains(first.System[0].Text, "%!") {
		t.Errorf("system prompt = %s", first.System[0].Text)
	}
	for _, tool := range first.Tools {
		if b, err := json.Marshal(tool.InputSchema); err != nil || strings.Contains(string(b), "workspaceId") {
			t.Errorf("%s asks for a workspace", tool.Name)
		}
	}
	if sent := c.claude.Sent(); !strings.Contains(sent, "the request with id 12") {
		t.Error("the AI does not know which request is open")
	}
	c.assertKeyHidden()

	// Only alice sees the chat, and only in its workspace.
	_, second := c.workspace("alice", "B")
	c.do("alice", http.MethodPost, fmt.Sprintf("/workspaces/%d/members", c.wsID), map[string]any{"email": "bob@example.test", "role": "viewer"}) // 404 before bob exists
	c.do("bob", http.MethodGet, "/me", nil).expect(http.StatusOK)
	c.do("alice", http.MethodPost, fmt.Sprintf("/workspaces/%d/members", c.wsID), map[string]any{"email": "bob@example.test", "role": "owner"}).expect(http.StatusCreated)
	for _, who := range [][2]string{{"bob", c.base}, {"alice", second}, {"carol", c.base}} {
		path := fmt.Sprintf("%s/ai-chats/%d", who[1], chat.ID)
		c.do(who[0], http.MethodGet, path, nil).expect(http.StatusNotFound)
		c.do(who[0], http.MethodDelete, path, nil).expect(http.StatusNotFound)
	}
	c.do("bob", http.MethodPut, "/ai/connections/claude", map[string]string{"key": aitest.Key}).expect(http.StatusNoContent)
	c.do("bob", http.MethodPost, fmt.Sprintf("%s/ai-chats/%d/messages", c.base, chat.ID), map[string]string{"text": "hi"}).expect(http.StatusNotFound)
	if l := get[struct{ Items []domain.AIChat }](c.testAPI, "bob", c.base+"/ai-chats").Items; len(l) != 0 {
		t.Errorf("bob sees %+v", l)
	}
	if l := get[struct{ Items []domain.AIChat }](c.testAPI, "alice", c.base+"/ai-chats").Items; len(l) != 1 || l[0].ID != chat.ID {
		t.Errorf("alice sees %+v", l)
	}
	c.do("alice", http.MethodDelete, fmt.Sprintf("%s/ai-chats/%d", c.base, chat.ID), nil).expect(http.StatusNoContent)
	c.do("alice", http.MethodGet, fmt.Sprintf("%s/ai-chats/%d", c.base, chat.ID), nil).expect(http.StatusNotFound)
}

func TestAIChatDeletesOnlyWhenConfirmed(t *testing.T) {
	t.Parallel()
	c := newChatAPI(t)
	c.connect()
	users, orders := c.addRequest("users"), c.addRequest("orders")
	chat := c.newChat("Delete")
	all := []string{"orders", "users"}

	// The AI asks to delete, and wants to do something else right after it.
	ask := func(id string, r domain.Request) {
		t.Helper()
		c.claude.Say(aitest.Answer{Blocks: []aitest.Block{deleteCall(id, r), {Tool: "list_requests", ID: id + "-next", Args: `{}`}}})
		stream := c.say(chat.ID, "Delete it")
		before := stream[len(stream)-2].Confirm
		got := c.chat(chat.ID)
		if before == nil || got.Confirm == nil || got.Confirm.CallID != id || got.Busy {
			t.Fatalf("not asked: %+v, %+v", before, got.AIChat)
		}
		if item := got.Confirm.Items[0]; item.ID != r.ID || item.Name != r.Name || item.Method != "GET" || item.URL != r.URL {
			t.Errorf("asked about %+v", item)
		}
		if names := c.requestNames(); !slices.Equal(names, all) {
			t.Fatalf("deleted before the answer: %v", names)
		}
	}
	results := func() []domain.AIChatEntry {
		t.Helper()
		var out []domain.AIChatEntry
		for _, e := range c.chat(chat.ID).Entries {
			if e.Kind == domain.AIEntryResult {
				out = append(out, e)
			}
		}
		return out[len(out)-2:]
	}

	ask("d1", users)
	c.decide(chat.ID, "d2", true).expect(http.StatusConflict)
	c.do("alice", http.MethodPost, fmt.Sprintf("%s/ai-chats/%d/decision", c.base, chat.ID), map[string]any{"callId": "d1"}).expect(http.StatusBadRequest)
	if names := c.requestNames(); !slices.Equal(names, all) {
		t.Fatalf("deleted without a valid answer: %v", names)
	}

	// No.
	c.claude.Say(text("I left it."))
	c.finished(c.decide(chat.ID, "d1", false))
	if r := results(); r[0].Status == domain.MCPDone || r[1].Tool != "list_requests" || r[1].Status != domain.MCPDone {
		t.Errorf("results = %+v", r)
	}
	if !strings.Contains(c.claude.Sent(), "said no") || !slices.Equal(c.requestNames(), all) {
		t.Fatalf("requests = %v", c.requestNames())
	}
	c.decide(chat.ID, "d1", true).expect(http.StatusConflict)

	// Writing something else is not a yes.
	ask("d3", users)
	c.claude.Say(text("Fine."))
	c.say(chat.ID, "yes") // only the button confirms
	if r := results(); r[0].Status != domain.MCPRefused || r[1].Status != domain.MCPRefused || c.chat(chat.ID).Confirm != nil {
		t.Errorf("results = %+v", r)
	}
	if names := c.requestNames(); !slices.Equal(names, all) {
		t.Fatalf("requests = %v", names)
	}

	// Yes.
	ask("d4", users)
	c.claude.Say(text("Deleted."))
	c.finished(c.decide(chat.ID, "d4", true))
	all = []string{"orders"}
	if names := c.requestNames(); !slices.Equal(names, all) {
		t.Fatalf("requests = %v", names)
	}
	if r := results(); r[0].Status != domain.MCPDone || r[0].ActivityID == 0 {
		t.Errorf("results = %+v", r)
	}
	c.decide(chat.ID, "d4", true).expect(http.StatusConflict)

	// What the person confirmed is what is deleted: a request that has another
	// name by now is another request.
	ask("d5", orders)
	c.do("alice", http.MethodPut, fmt.Sprintf("%s/requests/%d", c.base, orders.ID), map[string]any{"name": "keep", "protocol": "rest", "method": "GET", "url": "https://example.test/keep", "bodyType": "none"}).expect(http.StatusOK)
	c.claude.Say(text("It has changed."))
	c.finished(c.decide(chat.ID, "d5", true))
	if names := c.requestNames(); !slices.Equal(names, []string{"keep"}) {
		t.Errorf("requests = %v", names)
	}
}

func TestAIChatProblems(t *testing.T) {
	t.Parallel()
	c := newChatAPI(t)
	c.connect()
	users := c.addRequest("users")
	chat := c.newChat("Problems")
	last := func() domain.AIChatEntry {
		t.Helper()
		got := c.chat(chat.ID)
		if got.Busy {
			t.Error("the chat is still busy")
		}
		return got.Entries[len(got.Entries)-1]
	}
	for name, tc := range map[string]struct {
		answer            aitest.Answer
		stop, says, shows string
	}{
		"limit":     {aitest.Answer{Status: 429, Error: "slow down"}, "error", "limit", ""},
		"key":       {aitest.Answer{Status: 401, Error: "bad key " + aitest.Key}, "error", "Connect again", ""},
		"broken":    {aitest.Answer{Blocks: []aitest.Block{{Text: "I will now"}}, Error: "overloaded"}, "error", "", "I will now"},
		"empty":     {aitest.Answer{}, "error", "empty", ""},
		"refused":   {aitest.Answer{Blocks: []aitest.Block{{Text: "Well"}}, Stop: "refusal"}, "refused", "", ""},
		"too long":  {aitest.Answer{Blocks: []aitest.Block{{Text: "On and on"}}, Stop: "max_tokens"}, "length", "", "On and on"},
		"plain end": {text("Fine"), "", "", "Fine"},
	} {
		c.claude.Say(tc.answer)
		if tc.answer.Status == http.StatusTooManyRequests {
			c.claude.Say(tc.answer, tc.answer) // it is tried again twice
		}
		c.say(chat.ID, "Try "+name)
		if e := last(); e.Stop != tc.stop || !strings.Contains(e.Problem, tc.says) || !strings.Contains(e.Text, tc.shows) || tc.stop == "error" && e.Problem == "" {
			t.Errorf("%s: %+v", name, e)
		}
	}

	// A call that may be cut off is not run.
	c.claude.Say(aitest.Answer{Blocks: []aitest.Block{deleteCall("cut", users)}, Stop: "max_tokens"})
	c.say(chat.ID, "Delete it")
	if e := last(); e.Kind != domain.AIEntryResult || e.Status != domain.MCPRefused || c.chat(chat.ID).Confirm != nil {
		t.Errorf("cut off: %+v", e)
	}

	// The app stopped in the middle of a call.
	alice := domain.Actor{UserID: userID(c.testAPI, "alice"), WorkspaceID: c.wsID, Role: domain.RoleOwner}
	seq := last().Seq + 1
	if err := c.svc.LockAIChat(t.Context(), alice, chat.ID); err != nil {
		t.Fatal(err)
	}
	native := `{"role":"assistant","content":[{"type":"tool_use","id":"x1","name":"list_requests","input":{}},{"type":"tool_use","id":"x2","name":"list_requests","input":{}}]}`
	if err := c.svc.AppendAIEntry(t.Context(), alice, chat.ID, service.StoredAIEntry{Native: native,
		AIChatEntry: domain.AIChatEntry{Seq: seq, Kind: domain.AIEntryAssistant},
		Calls:       []service.AIToolCall{{ID: "x1", Name: "list_requests"}, {ID: "x2", Name: "list_requests"}}}); err != nil {
		t.Fatal(err)
	}
	c.do("alice", http.MethodPost, fmt.Sprintf("%s/ai-chats/%d/messages", c.base, chat.ID), map[string]string{"text": "hi"}).expect(http.StatusConflict)
	c.do("alice", http.MethodDelete, fmt.Sprintf("%s/ai-chats/%d", c.base, chat.ID), nil).expect(http.StatusConflict)
	if _, err := c.db.ExecContext(t.Context(), "UPDATE ai_chats SET busy_until = UTC_TIMESTAMP() - INTERVAL 1 SECOND"); err != nil {
		t.Fatal(err)
	}
	c.claude.Say(text("Going on"))
	c.say(chat.ID, "Go on")
	if e := last(); e.Text != "Going on" || !strings.Contains(c.claude.Sent(), "not known whether this was done") {
		t.Errorf("after a crash: %+v", e)
	}

	// It never works forever.
	for i := range 40 {
		c.claude.Say(use(fmt.Sprintf("s%d", i), "list_requests", `{}`))
	}
	c.say(chat.ID, "Loop")
	if e := last(); e.Stop != "steps" {
		t.Errorf("after many steps: %+v", e)
	}

	// Credentials in a message do not reach the provider.
	c.claude.Say(text("Use a profile"))
	c.say(chat.ID, "Add Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.canary.sig")
	entries := c.chat(chat.ID).Entries
	if e := entries[len(entries)-2]; !e.Masked || strings.Contains(e.Text, "canary") || strings.Contains(c.claude.Sent(), "canary") {
		t.Errorf("a token was passed on: %+v", e)
	}

	path := fmt.Sprintf("%s/ai-chats/%d/messages", c.base, chat.ID)
	for _, body := range []any{map[string]any{"text": " "}, map[string]any{"text": strings.Repeat("x", 32_001)}, map[string]any{"text": "x", "open": map[string]any{"type": "run", "id": 1}}} {
		c.do("alice", http.MethodPost, path, body).expect(http.StatusBadRequest)
	}
	c.do("alice", http.MethodDelete, "/ai/connections/claude", nil).expect(http.StatusOK)
	c.do("alice", http.MethodPost, path, map[string]string{"text": "x"}).expect(http.StatusConflict)
	if last().Text != "Use a profile" {
		t.Error("a refused message was stored")
	}
	c.assertKeyHidden()
}

func TestAIChatStop(t *testing.T) {
	t.Parallel()
	c := newChatAPI(t)
	c.connect()
	srv := httptest.NewServer(c.handler)
	t.Cleanup(srv.Close)
	post := func(ctx context.Context, id uint64) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s/api/v1%s/ai-chats/%d/messages", srv.URL, c.base, id), strings.NewReader(`{"text":"Tell me"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-User", "alice")
		return http.DefaultClient.Do(req)
	}
	for _, how := range []string{"person", "shutdown"} { // nothing works after the shutdown
		chat := c.newChat(how)
		c.claude.Say(aitest.Answer{Blocks: []aitest.Block{{Text: "Once upon a time"}}, Wait: make(chan struct{})})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		res, err := post(ctx, chat.ID)
		if err != nil || res.StatusCode != http.StatusOK || res.Header.Get("X-Accel-Buffering") != "no" {
			t.Fatalf("%s: %v, %v", how, res, err)
		}
		dec, said := json.NewDecoder(res.Body), ""
		for said != "Once upon a time" {
			var e streamed
			if err := dec.Decode(&e); err != nil {
				t.Fatalf("%s: %v after %q", how, err, said)
			}
			said += e.Text
		}
		if !c.chat(chat.ID).Busy {
			t.Errorf("%s: not busy", how)
		}
		if second, err := post(t.Context(), chat.ID); err != nil {
			t.Error(err)
		} else if _ = second.Body.Close(); second.StatusCode != http.StatusConflict {
			t.Errorf("%s: a second message at the same time: %d", how, second.StatusCode)
		}
		if how == "person" {
			cancel()
		} else {
			c.engine.Stop()
		}
		waitFor(t, how+": the chat is free", func() bool { return !c.chat(chat.ID).Busy })
		_ = res.Body.Close()
		got := c.chat(chat.ID).Entries
		if e := got[len(got)-1]; len(got) != 2 || e.Text != "Once upon a time" || e.Stop != "stopped" {
			t.Errorf("%s: entries = %+v", how, got)
		}
	}
	waitFor(t, "the provider is told", func() bool { return c.claude.Gone() == 2 })
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited too long until %s", what)
}
