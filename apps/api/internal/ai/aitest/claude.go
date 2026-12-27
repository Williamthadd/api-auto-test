// Package aitest has servers that behave like AI providers, for tests.
package aitest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Key is the key that the servers accept.
const Key = "sk-ant-api03-test-key-0123456789"

// Block is a part of an answer.
type Block struct {
	Text     string
	Note     string // a progress note
	Thinking bool   // thoughts that are not shown
	Tool     string // the name of a tool to call, with Args
	ID       string
	Args     string // JSON
	Fallback string // another model takes over
}

// Answer is what the model says next.
type Answer struct {
	Blocks []Block
	Stop   string        // default: tool_use if a tool is called, else end_turn
	Status int           // an HTTP error instead of an answer
	Error  string        // its message, or with status 200 an error in the middle of the answer
	Code   any           // of the error, for the Responses API
	Wait   chan struct{} // before the end, wait until this is closed or the client is gone
}

// Claude is a server that behaves like the Claude API.
type Claude struct {
	*httptest.Server
	t testing.TB

	mu       sync.Mutex
	answers  []Answer
	requests []ClaudeRequest
	raw      []string
	gone     int
}

// ClaudeRequest is what a client sent.
type ClaudeRequest struct {
	Model     string `json:"model"`
	Fallbacks any    `json:"fallbacks"`
	Thinking  struct {
		Type    string `json:"type"`
		Display string `json:"display"`
	} `json:"thinking"`
	System []struct{ Text string } `json:"system"`
	Tools  []struct {
		Name        string         `json:"name"`
		InputSchema map[string]any `json:"input_schema"`
	} `json:"tools"`
	Messages []struct {
		Role    string            `json:"role"`
		Content []json.RawMessage `json:"content"`
	} `json:"messages"`
	Beta string `json:"-"`
}

// NewClaude starts the server.
func NewClaude(t testing.TB) *Claude {
	c := &Claude{t: t}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", c.models)
	mux.HandleFunc("POST /v1/messages", c.messages)
	c.Server = httptest.NewServer(mux)
	t.Cleanup(c.Close)
	return c
}

// Say sets the next answers.
func (c *Claude) Say(answers ...Answer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.answers = append(c.answers, answers...)
}

// Requests returns what was asked so far.
func (c *Claude) Requests() []ClaudeRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]ClaudeRequest(nil), c.requests...)
}

// Sent returns everything that was sent to the server, as text.
func (c *Claude) Sent() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.raw, "\n")
}

func (c *Claude) refuse(w http.ResponseWriter, status int, kind, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]any{"type": kind, "message": message}})
}

func (c *Claude) authorized(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Authorization") == "Bearer "+Key && r.Header.Get("X-Api-Key") == "" { // as the SDK sends it
		return true
	}
	c.refuse(w, http.StatusUnauthorized, "authentication_error", "invalid key "+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	return false
}

func (c *Claude) models(w http.ResponseWriter, r *http.Request) {
	if !c.authorized(w, r) {
		return
	}
	model := func(id, name string, adaptive bool) map[string]any {
		return map[string]any{"type": "model", "id": id, "display_name": name, "lifecycle": "active", "created_at": "2026-12-01T00:00:00Z",
			"capabilities": map[string]any{"thinking": map[string]any{"supported": true, "types": map[string]any{"adaptive": map[string]any{"supported": adaptive}}}}}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"has_more": false, "data": []any{
		model("claude-haiku-5-5", "Claude Haiku 5.5", true), model("claude-opus-5-6", "Claude Opus 5.6", true), model("claude-haiku-4-5", "Claude Haiku 4.5", false)}})
}

func (c *Claude) messages(w http.ResponseWriter, r *http.Request) {
	if !c.authorized(w, r) {
		return
	}
	body, err := io.ReadAll(r.Body)
	var in ClaudeRequest
	if err == nil {
		err = json.Unmarshal(body, &in)
	}
	if err != nil {
		c.t.Errorf("claude got a request it cannot read: %v", err)
		c.refuse(w, http.StatusBadRequest, "invalid_request_error", "unreadable")
		return
	}
	in.Beta = strings.Join(r.Header.Values("Anthropic-Beta"), ",")
	c.mu.Lock()
	c.requests, c.raw = append(c.requests, in), append(c.raw, string(body))
	if problem := c.check(in); problem != "" {
		c.mu.Unlock()
		c.t.Errorf("claude would refuse this request: %s", problem)
		c.refuse(w, http.StatusBadRequest, "invalid_request_error", problem)
		return
	}
	if len(c.answers) == 0 {
		c.mu.Unlock()
		c.t.Error("claude was asked more often than expected")
		c.refuse(w, http.StatusInternalServerError, "api_error", "no answer left")
		return
	}
	a := c.answers[0]
	c.answers = c.answers[1:]
	n := len(c.requests)
	c.mu.Unlock()
	if a.Status != 0 {
		c.refuse(w, a.Status, map[int]string{429: "rate_limit_error", 529: "overloaded_error"}[a.Status], a.Error)
		return
	}
	c.stream(w, r, n, a)
}

// check applies the rules of the API that a wrong history breaks: every call has
// its result right behind it, and what was sent before has not changed.
func (c *Claude) check(in ClaudeRequest) string {
	open := map[string]bool{}
	for i, m := range in.Messages {
		if len(m.Content) == 0 {
			return fmt.Sprintf("message %d is empty", i)
		}
		for _, raw := range m.Content {
			var b struct {
				Type, ID string
				CallID   string `json:"tool_use_id"`
			}
			if json.Unmarshal(raw, &b) != nil {
				return "unreadable block"
			}
			switch b.Type {
			case "tool_use":
				open[b.ID] = true
				continue
			case "tool_result":
				if !open[b.CallID] {
					return "a result without its call"
				}
				delete(open, b.CallID)
				continue
			}
			if m.Role == "user" && len(open) > 0 {
				return "a call without its result"
			}
		}
	}
	if len(open) > 0 {
		return "a call without its result"
	}
	for i := len(c.requests) - 2; i >= 0; i-- { // the last request of the same conversation
		before := c.requests[i]
		if string(before.Messages[0].Content[0]) != string(in.Messages[0].Content[0]) {
			continue
		}
		if len(before.Messages) > len(in.Messages) {
			return "the conversation became shorter"
		}
		for j := range before.Messages {
			a, _ := json.Marshal(before.Messages[j])
			b, _ := json.Marshal(in.Messages[j])
			if string(a) != string(b) {
				return fmt.Sprintf("message %d changed from %s to %s", j, a, b)
			}
		}
		break
	}
	return ""
}

func (c *Claude) stream(w http.ResponseWriter, r *http.Request, n int, a Answer) {
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(kind string, v map[string]any) {
		v["type"] = kind
		b, _ := json.Marshal(v)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, b)
		w.(http.Flusher).Flush()
	}
	send("message_start", map[string]any{"message": map[string]any{"id": fmt.Sprintf("msg_%d", n), "type": "message", "role": "assistant", "model": "m",
		"content": []any{}, "stop_reason": nil, "stop_sequence": nil, "usage": map[string]any{"input_tokens": 1, "output_tokens": 1}}})
	stop := "end_turn"
	for i, b := range a.Blocks {
		start := map[string]any{"type": "text", "text": ""}
		var deltas []map[string]any
		half := func(s string) (string, string) { return s[:len(s)/2], s[len(s)/2:] }
		switch {
		case b.Tool != "":
			stop = "tool_use"
			start = map[string]any{"type": "tool_use", "id": b.ID, "name": b.Tool, "input": map[string]any{}}
			x, y := half(b.Args)
			deltas = append(deltas, map[string]any{"type": "input_json_delta", "partial_json": x}, map[string]any{"type": "input_json_delta", "partial_json": y})
		case b.Fallback != "":
			start = map[string]any{"type": "fallback", "from": map[string]any{"model": "m"}, "to": map[string]any{"model": b.Fallback}}
		case b.Note != "" || b.Thinking:
			start = map[string]any{"type": "thinking", "thinking": "", "signature": ""}
			if b.Note != "" {
				deltas = append(deltas, map[string]any{"type": "thinking_delta", "thinking": b.Note})
			}
			deltas = append(deltas, map[string]any{"type": "signature_delta", "signature": fmt.Sprintf("sig-%d-%d", n, i)})
		default:
			x, y := half(b.Text)
			deltas = append(deltas, map[string]any{"type": "text_delta", "text": x}, map[string]any{"type": "text_delta", "text": y})
		}
		send("content_block_start", map[string]any{"index": i, "content_block": start})
		for _, d := range deltas {
			send("content_block_delta", map[string]any{"index": i, "delta": d})
		}
		send("content_block_stop", map[string]any{"index": i})
	}
	if a.Error != "" {
		send("error", map[string]any{"error": map[string]any{"type": "overloaded_error", "message": a.Error}})
		return
	}
	if a.Wait != nil {
		select {
		case <-a.Wait:
		case <-r.Context().Done():
			c.mu.Lock()
			c.gone++
			c.mu.Unlock()
			return
		}
	}
	if a.Stop != "" {
		stop = a.Stop
	}
	send("message_delta", map[string]any{"delta": map[string]any{"stop_reason": stop, "stop_sequence": nil}, "usage": map[string]any{"output_tokens": 5}})
	send("message_stop", map[string]any{})
}

// Gone is how many answers the client did not wait for.
func (c *Claude) Gone() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gone
}
