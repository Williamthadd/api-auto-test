package ai_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/internal/ai"
	"github.com/williamthadd/api-auto-test/apps/api/internal/ai/aitest"
)

func TestClaudeModels(t *testing.T) {
	// A key of the person's own shell must not be used or sent.
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-of-the-environment")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "token-of-the-environment")
	srv := aitest.NewClaude(t)
	c := ai.NewAnthropic(srv.URL)
	models, err := c.Models(t.Context(), aitest.Key)
	if want := []ai.Model{{ID: "claude-opus-5-6", Name: "Claude Opus 5.6"}, {ID: "claude-haiku-5-5", Name: "Claude Haiku 5.5"}}; err != nil || !slices.Equal(models, want) {
		t.Errorf("models = %+v, %v", models, err)
	}
	_, err = c.Models(t.Context(), "sk-ant-wrong")
	var e *ai.Error
	if !errors.As(err, &e) || e.Kind != ai.KeyRejected || strings.Contains(e.Message, "sk-ant-wrong") {
		t.Errorf("wrong key: %v", err)
	}
	srv.Close()
	if _, err = c.Models(t.Context(), aitest.Key); !errors.As(err, &e) || e.Kind != ai.Unavailable || !strings.Contains(e.Message, "cannot be reached") {
		t.Errorf("no server: %v", err)
	}
}

func claudeRequest(model string, messages ...ai.Message) ai.Request {
	return ai.Request{Model: model, System: "Be brief.", Messages: messages,
		Tools: []ai.Tool{{Name: "add", Description: "Adds.", Schema: json.RawMessage(`{"type":"object","properties":{"a":{"type":"integer"}},"required":["a"],"additionalProperties":false}`)}}}
}

func TestClaudeReply(t *testing.T) {
	srv := aitest.NewClaude(t)
	c := ai.NewAnthropic(srv.URL)
	var text strings.Builder
	var notes []string
	on := func(e ai.Event) {
		text.WriteString(e.Text)
		if e.Note != "" {
			notes = append(notes, e.Note)
		}
	}
	history := []ai.Message{{User: "Add 1"}}
	srv.Say(aitest.Answer{Blocks: []aitest.Block{{Thinking: true}, {Text: "I add it."}, {Note: "Adding 1 now."}, {Tool: "add", ID: "c1", Args: `{"a": 1}`}, {Tool: "add", ID: "c2", Args: `{"a": 2}`}}})
	r, err := c.Reply(t.Context(), aitest.Key, claudeRequest("claude-opus-5-6", history...), on)
	if err != nil {
		t.Fatal(err)
	}
	if r.Stop != ai.StopTools || r.Text != "I add it." || text.String() != r.Text || !slices.Equal(notes, []string{"Adding 1 now."}) ||
		len(r.Calls) != 2 || r.Calls[1].ID != "c2" || string(r.Calls[0].Args) != `{"a": 1}` {
		t.Errorf("reply = %+v, streamed %q, notes %q", r, text.String(), notes)
	}
	if n := strings.Count(string(r.Native), `"signature":"sig-`); n != 2 {
		t.Errorf("%d thinking blocks are kept, want 2: %s", n, r.Native)
	}

	// The server checks that the history is complete and has not changed.
	history = append(history, ai.Message{Native: r.Native}, ai.Message{Results: []ai.Result{{CallID: "c1", Text: "1"}, {CallID: "c2", Text: "no", IsError: true}}})
	srv.Say(aitest.Answer{Blocks: []aitest.Block{{Text: "Done."}}})
	if r, err = c.Reply(t.Context(), aitest.Key, claudeRequest("claude-opus-5-6", history...), on); err != nil || r.Stop != ai.StopDone || r.Text != "Done." {
		t.Errorf("second reply = %+v, %v", r, err)
	}
	history = append(history, ai.Message{Native: r.Native}, ai.Message{User: "Go on"}, ai.Message{Text: "I was cut o"}, ai.Message{User: "And?"})
	srv.Say(aitest.Answer{Blocks: []aitest.Block{{Text: "x"}}})
	if _, err = c.Reply(t.Context(), aitest.Key, claudeRequest("claude-opus-5-6", history...), on); err != nil {
		t.Error(err)
	}

	in := srv.Requests()[0]
	if in.Thinking.Type != "adaptive" || in.Thinking.Display != "updates" || in.Fallbacks != "default" || !strings.Contains(in.Beta, "server-side-fallback") ||
		!strings.Contains(in.Beta, "thinking-display-updates") || in.System[0].Text != "Be brief." || in.Tools[0].InputSchema["additionalProperties"] != false {
		t.Errorf("request = %+v", in)
	}
	srv.Say(aitest.Answer{Blocks: []aitest.Block{{Text: "x"}}})
	if _, err = c.Reply(t.Context(), aitest.Key, claudeRequest("claude-haiku-5-5", ai.Message{User: "Hi"}), on); err != nil {
		t.Error(err)
	}
	if in = srv.Requests()[3]; in.Thinking.Display != "" || in.Fallbacks != nil || in.Beta != "" {
		t.Errorf("request for a model without these features = %+v", in)
	}
}

func TestClaudeStops(t *testing.T) {
	srv := aitest.NewClaude(t)
	c := ai.NewAnthropic(srv.URL)
	ask := func(a aitest.Answer) (ai.Reply, error) {
		srv.Say(a)
		return c.Reply(t.Context(), aitest.Key, claudeRequest("claude-opus-5-6", ai.Message{User: t.Name()}), func(ai.Event) {})
	}
	for stop, want := range map[string]ai.Stop{"max_tokens": ai.StopLength, "model_context_window_exceeded": ai.StopLength, "refusal": ai.StopRefused, "end_turn": ai.StopDone} {
		if r, err := ask(aitest.Answer{Blocks: []aitest.Block{{Text: "x"}}, Stop: stop}); err != nil || r.Stop != want {
			t.Errorf("%s = %+v, %v", stop, r, err)
		}
	}
	if r, err := ask(aitest.Answer{}); err != nil || r.Native != nil || r.Text != "" {
		t.Errorf("empty answer = %+v, %v", r, err)
	}

	// Another model took over: what the first one started does not count.
	r, err := ask(aitest.Answer{Blocks: []aitest.Block{{Thinking: true}, {Text: "First"}, {Tool: "add", ID: "old", Args: `{"a":1}`}, {Fallback: "claude-opus-4-8"},
		{Thinking: true}, {Text: "Second"}, {Tool: "add", ID: "new", Args: `{"a":2}`}}})
	if err != nil || len(r.Calls) != 1 || r.Calls[0].ID != "new" || strings.Contains(string(r.Native), `"old"`) || strings.Count(string(r.Native), `"signature"`) != 1 ||
		!strings.Contains(string(r.Native), "First") || !strings.Contains(string(r.Native), `"fallback"`) {
		t.Errorf("after a fallback = %+v, %v\n%s", r, err, r.Native)
	}

	for _, tc := range []struct {
		a    aitest.Answer
		kind ai.ErrorKind
	}{
		{aitest.Answer{Status: 400, Error: "prompt is too long for " + aitest.Key}, ai.Rejected},
		{aitest.Answer{Status: 402, Error: "no credit"}, ai.NoCredit},
		{aitest.Answer{Error: "Overloaded"}, ai.Unavailable},
	} {
		var e *ai.Error
		if _, err := ask(tc.a); !errors.As(err, &e) || e.Kind != tc.kind || !strings.Contains(e.Message, "It said: ") || strings.Contains(e.Message, aitest.Key) {
			t.Errorf("%+v: %v", tc.a, err)
		}
	}
	if n := len(srv.Requests()); n != 9 {
		t.Errorf("%d requests: an error in the middle of an answer was repeated", n)
	}
}

func TestClaudeCanceled(t *testing.T) {
	srv := aitest.NewClaude(t)
	c := ai.NewAnthropic(srv.URL)
	ctx, cancel := context.WithCancel(t.Context())
	wait := make(chan struct{})
	defer close(wait)
	srv.Say(aitest.Answer{Blocks: []aitest.Block{{Text: "Working"}}, Wait: wait})
	_, err := c.Reply(ctx, aitest.Key, claudeRequest("claude-opus-5-6", ai.Message{User: "x"}), func(e ai.Event) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}
