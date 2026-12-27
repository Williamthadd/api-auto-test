package ai_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/internal/ai"
	"github.com/williamthadd/api-auto-test/apps/api/internal/ai/aitest"
)

var responsesClients = map[aitest.Kind]func(string) ai.Client{
	aitest.OpenAI:     func(u string) ai.Client { return ai.NewOpenAI(u) },
	aitest.ChatGPT:    func(u string) ai.Client { return ai.NewChatGPT(u) },
	aitest.OpenRouter: func(u string) ai.Client { return ai.NewOpenRouter(u) },
}

// responsesOf starts a provider and returns it with its client and a valid token.
func responsesOf(t *testing.T, kind aitest.Kind) (*aitest.Responses, ai.Client, string) {
	t.Helper()
	srv := aitest.NewResponses(t, kind)
	c := responsesClients[kind](srv.URL)
	if kind != aitest.ChatGPT {
		return srv, c, aitest.Key
	}
	s, err := logIn(t, srv, c.(ai.Login), attempt(ai.Registration{}))
	if err != nil {
		t.Fatal(err)
	}
	return srv, c, s.Token
}

func TestResponsesModels(t *testing.T) {
	for kind, want := range map[aitest.Kind][]ai.Model{
		aitest.OpenAI:     {{ID: "gpt-6.2-sol", Name: "gpt-6.2-sol"}, {ID: "gpt-6.3-astra", Name: "gpt-6.3-astra"}, {ID: "gpt-5.4", Name: "gpt-5.4"}, {ID: "gpt-5.4-mini", Name: "gpt-5.4-mini"}},
		aitest.ChatGPT:    {{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra"}, {ID: "gpt-6.2-sol", Name: "GPT-6.2 Sol"}},
		aitest.OpenRouter: {{ID: "anthropic/claude-opus-5.6", Name: "Anthropic: Claude Opus 5.6"}, {ID: "a/alpha", Name: "A: Alpha"}, {ID: "x/zeta", Name: "X: Zeta"}},
	} {
		srv, c, token := responsesOf(t, kind)
		if models, err := c.Models(t.Context(), token); err != nil || !slices.Equal(models, want) {
			t.Errorf("%s: models = %+v, %v", kind, models, err)
		}
		_, err := c.Models(t.Context(), "sk-wrong")
		var e *ai.Error
		if !errors.As(err, &e) || e.Kind != ai.KeyRejected || strings.Contains(e.Message, "sk-wrong") {
			t.Errorf("%s: wrong key: %v", kind, err)
		}
		srv.Close()
		if _, err = c.Models(t.Context(), token); !errors.As(err, &e) || e.Kind != ai.Unavailable || !strings.Contains(e.Message, "cannot be reached") {
			t.Errorf("%s: no server: %v", kind, err)
		}
	}
}

func TestResponsesReply(t *testing.T) {
	for kind := range responsesClients {
		t.Run(string(kind), func(t *testing.T) {
			srv, c, token := responsesOf(t, kind)
			var text strings.Builder
			on := func(e ai.Event) { text.WriteString(e.Text + e.Note) }
			history := []ai.Message{{User: "Add <1> & 2"}}
			srv.Say(aitest.Answer{Status: 429, Code: "rate_limit_exceeded", Error: "slow down"}, // the client asks again
				aitest.Answer{Blocks: []aitest.Block{{Thinking: true}, {Text: "First 1."}, {Text: "Then 2."}, {Tool: "add", ID: "c1", Args: `{"a": 1}`}, {Tool: "add", ID: "c2"}}})
			r, err := c.Reply(t.Context(), token, claudeRequest("m", history...), on)
			if err != nil {
				t.Fatal(err)
			}
			if r.Stop != ai.StopTools || r.Text != "First 1.\n\nThen 2." || text.String() != r.Text || len(r.Calls) != 2 || r.Calls[0].ID != "c1" ||
				r.Calls[0].Name != "add" || string(r.Calls[0].Args) != `{"a": 1}` || string(r.Calls[1].Args) != "{}" {
				t.Errorf("reply = %+v, streamed %q", r, text.String())
			}

			// The server checks that the history is complete and has not changed.
			history = append(history, ai.Message{Native: r.Native}, ai.Message{Results: []ai.Result{{CallID: "c1", Text: "1"}, {CallID: "c2", Text: "no", IsError: true}}})
			srv.Say(aitest.Answer{Blocks: []aitest.Block{{Text: "Done."}}})
			if r, err = c.Reply(t.Context(), token, claudeRequest("m", history...), on); err != nil || r.Stop != ai.StopDone || r.Text != "Done." || len(r.Calls) != 0 {
				t.Errorf("second reply = %+v, %v", r, err)
			}
			history = append(history, ai.Message{Native: r.Native}, ai.Message{User: "Go on"}, ai.Message{Text: "I was cut o"}, ai.Message{User: "And?"})
			srv.Say(aitest.Answer{Blocks: []aitest.Block{{Text: "x"}}})
			if _, err = c.Reply(t.Context(), token, claudeRequest("m", history...), on); err != nil {
				t.Error(err)
			}
			sent := strings.Join(srv.Inputs()[3], "\n")
			for _, part := range []string{`"encrypted_content":"sealed`, `"output":"Error: no"`, `"output":"1"`, "I was cut o"} {
				if !strings.Contains(sent, part) {
					t.Errorf("%s is missing in %s", part, sent)
				}
			}
			if all := srv.Sent(); !strings.Contains(all, `"instructions":"Be brief."`) || !strings.Contains(all, `"strict":false`) {
				t.Errorf("requests = %s", all)
			}
		})
	}
}

func TestResponsesStops(t *testing.T) {
	srv, c, token := responsesOf(t, aitest.ChatGPT)
	ask := func(a aitest.Answer) (ai.Reply, error) {
		srv.Say(a)
		return c.Reply(t.Context(), token, claudeRequest("m", ai.Message{User: t.Name()}), func(ai.Event) {})
	}
	for stop, want := range map[string]ai.Stop{"max_output_tokens": ai.StopLength, "content_filter": ai.StopRefused, "refusal": ai.StopRefused} {
		r, err := ask(aitest.Answer{Blocks: []aitest.Block{{Text: "I can"}, {Tool: "add", ID: "c", Args: `{"a"`}}, Stop: stop})
		if err != nil || r.Stop != want || r.Text != "I can" || r.Native != nil || len(r.Calls) != 0 { // nothing of it can be sent back
			t.Errorf("%s = %+v, %v", stop, r, err)
		}
	}
	if r, err := ask(aitest.Answer{}); err != nil || r.Native != nil || r.Text != "" || r.Stop != ai.StopDone {
		t.Errorf("empty answer = %+v, %v", r, err)
	}
	for _, tc := range []struct {
		a     aitest.Answer
		kind  ai.ErrorKind
		words string
	}{
		{aitest.Answer{Status: 400, Error: "no such model with " + token}, ai.Rejected, "It said: no such model with [[hidden]]"},
		{aitest.Answer{Status: 429, Code: "insufficient_quota", Error: "You exceeded your quota"}, ai.NoCredit, "no credit"},
		{aitest.Answer{Status: 429, Code: "subscription_sharing_usage_limit_exceeded", Error: "x"}, ai.Limited, "Manage usage"},
		{aitest.Answer{Code: "subscription_sharing_usage_limit_exceeded", Error: "x"}, ai.Limited, "Manage usage"},
		{aitest.Answer{Status: 403, Code: "subscription_sharing_user_not_eligible", Error: "x"}, ai.Rejected, "workspace"},
		{aitest.Answer{Status: 403, Code: "detail", Error: "not in this region"}, ai.Rejected, "not in this region"},
		{aitest.Answer{Status: 400, Code: "context_length_exceeded", Error: "x"}, ai.Rejected, "too long"},
		{aitest.Answer{Status: 402, Code: 402, Error: "add credits"}, ai.NoCredit, "add credits"},
		{aitest.Answer{Code: "server_error", Error: "oh"}, ai.Unavailable, "oh"},
		{aitest.Answer{Code: 429, Error: "slow", Stop: "error"}, ai.Limited, "slow"},
		{aitest.Answer{Blocks: []aitest.Block{{Text: "x"}}, Stop: "broken"}, ai.Unavailable, "broke off"},
	} {
		var e *ai.Error
		if _, err := ask(tc.a); !errors.As(err, &e) || e.Kind != tc.kind || !strings.Contains(e.Message, tc.words) || strings.Contains(e.Message, token) {
			t.Errorf("%+v: %v", tc.a, err)
		}
	}
	busy := aitest.Answer{Status: 503, Error: "busy"}
	srv.Say(busy, busy)
	before := len(srv.Inputs())
	if _, err := ask(busy); err == nil || len(srv.Inputs())-before != 3 {
		t.Errorf("a busy provider was asked %d times: %v", len(srv.Inputs())-before, err)
	}
}

func TestResponsesCanceled(t *testing.T) {
	srv, c, token := responsesOf(t, aitest.OpenAI)
	ctx, cancel := context.WithCancel(t.Context())
	wait := make(chan struct{})
	defer close(wait)
	srv.Say(aitest.Answer{Blocks: []aitest.Block{{Text: "Working"}}, Wait: wait})
	_, err := c.Reply(ctx, token, claudeRequest("m", ai.Message{User: "x"}), func(ai.Event) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}
