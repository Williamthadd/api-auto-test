package ai

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"
)

const (
	claudeName    = "Claude"
	claudeDefault = "claude-opus-5-6"
	claudeAPI     = "https://api.anthropic.com"
	// claudeMaxTokens bounds one answer, thinking included.
	claudeMaxTokens = 64_000
	// claudeInterrupted is a placeholder in answers that were cut off, not a note.
	claudeInterrupted = "This part of the response was interrupted before it finished."
)

var (
	// Models that return their notes between tool calls only when asked to.
	claudeUpdates = regexp.MustCompile(`^claude-(?:(?:fable|mythos)-5|(?:opus|sonnet)-5-[5-9])`)
	// Models whose refusals another model can take over on the server.
	claudeFallbacks = regexp.MustCompile(`^claude-(?:(?:fable|mythos)-5|opus-5|sonnet-5-[5-9])`)
)

// Anthropic is Claude, through the official SDK.
type Anthropic struct {
	baseURL string
	http    *http.Client
}

// NewAnthropic returns the client for Claude. baseURL is empty except in tests.
func NewAnthropic(baseURL string) *Anthropic {
	return &Anthropic{baseURL: cmp.Or(baseURL, claudeAPI), http: httpClient()}
}

// service uses only what it is given: nothing of the environment of the process.
func (c *Anthropic) service(token string) anthropic.BetaService {
	return anthropic.NewClient(option.WithoutEnvironmentDefaults(), option.WithBaseURL(c.baseURL),
		option.WithHTTPClient(c.http), option.WithAPIKey(token)).Beta
}

// Models implements Client.
func (c *Anthropic) Models(ctx context.Context, token string) ([]Model, error) {
	beta := c.service(token)
	var out []Model
	pages := beta.Models.ListAutoPaging(ctx, anthropic.BetaModelListParams{Limit: anthropic.Int(100)})
	for pages.Next() {
		m := pages.Current()
		if m.Capabilities.Thinking.Types.Adaptive.Supported && m.Lifecycle != anthropic.BetaModelInfoLifecycleRetired {
			out = append(out, Model{ID: m.ID, Name: cmp.Or(m.DisplayName, m.ID)})
		}
	}
	if err := pages.Err(); err != nil {
		return nil, claudeError(ctx, err, token)
	}
	slices.SortStableFunc(out, func(a, b Model) int { // the default first, then as listed: newest first
		return cmp.Compare(btoi(b.ID == claudeDefault), btoi(a.ID == claudeDefault))
	})
	return out, nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Reply implements Client.
func (c *Anthropic) Reply(ctx context.Context, token string, r Request, on func(Event)) (Reply, error) {
	params, err := claudeParams(r)
	if err != nil {
		return Reply{}, err
	}
	beta := c.service(token)
	stream := beta.Messages.NewStreaming(ctx, params)
	defer func() { _ = stream.Close() }()
	var msg anthropic.BetaMessage
	var notes claudeNotes
	for stream.Next() {
		event := stream.Current()
		if err := msg.Accumulate(event); err != nil {
			return Reply{}, &Error{Kind: Unavailable, Message: "The answer of Claude could not be read. Try again."}
		}
		switch e := event.AsAny().(type) {
		case anthropic.BetaRawContentBlockDeltaEvent:
			switch d := e.Delta.AsAny().(type) {
			case anthropic.BetaTextDelta:
				on(Event{Text: d.Text})
			case anthropic.BetaThinkingDelta:
				notes.add(d.Thinking)
			}
		case anthropic.BetaRawContentBlockStopEvent:
			notes.end(on)
		}
	}
	if err := stream.Err(); err != nil {
		return Reply{}, claudeError(ctx, err, token)
	}
	return claudeReply(msg)
}

// claudeNotes collects a note. Only complete ones are passed on.
type claudeNotes struct{ text strings.Builder }

func (n *claudeNotes) add(s string) { n.text.WriteString(s) }

func (n *claudeNotes) end(on func(Event)) {
	if s := strings.TrimSpace(n.text.String()); s != "" && s != claudeInterrupted {
		on(Event{Note: s})
	}
	n.text.Reset()
}

func claudeParams(r Request) (anthropic.BetaMessageNewParams, error) {
	thinking := anthropic.BetaThinkingConfigAdaptiveParam{}
	p := anthropic.BetaMessageNewParams{
		Model:        r.Model,
		MaxTokens:    claudeMaxTokens,
		System:       []anthropic.BetaTextBlockParam{{Text: r.System}},
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortMedium},
		CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
	}
	if claudeUpdates.MatchString(r.Model) {
		thinking.Display = anthropic.BetaThinkingConfigAdaptiveDisplayUpdates
		p.Betas = append(p.Betas, anthropic.AnthropicBetaThinkingDisplayUpdates2026_08_18)
	}
	if claudeFallbacks.MatchString(r.Model) {
		p.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
		p.Betas = append(p.Betas, anthropic.AnthropicBetaServerSideFallback2026_07_01)
	}
	p.Thinking = anthropic.BetaThinkingConfigParamUnion{OfAdaptive: &thinking}
	for _, t := range r.Tools {
		var schema map[string]any
		if err := json.Unmarshal(t.Schema, &schema); err != nil {
			return p, fmt.Errorf("schema of tool %s: %w", t.Name, err)
		}
		p.Tools = append(p.Tools, anthropic.BetaToolUnionParam{OfTool: &anthropic.BetaToolParam{
			Name: t.Name, Description: anthropic.String(t.Description), InputSchema: anthropic.BetaToolInputSchema(schema)}})
	}
	for _, m := range r.Messages {
		switch {
		case len(m.Native) > 0:
			p.Messages = append(p.Messages, param.Override[anthropic.BetaMessageParam](m.Native))
		case len(m.Results) > 0:
			blocks := make([]anthropic.BetaContentBlockParamUnion, len(m.Results))
			for i, res := range m.Results {
				blocks[i] = anthropic.NewBetaToolResultBlock(res.CallID, res.Text, res.IsError)
			}
			p.Messages = append(p.Messages, anthropic.NewBetaUserMessage(blocks...))
		case m.User != "":
			p.Messages = append(p.Messages, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(m.User)))
		case m.Text != "":
			p.Messages = append(p.Messages, anthropic.BetaMessageParam{OfAssistant: &anthropic.BetaAssistantMessageParam{
				Content: []anthropic.BetaContentBlockParamUnion{anthropic.NewBetaTextBlock(m.Text)}}})
		}
	}
	return p, nil
}

func claudeReply(msg anthropic.BetaMessage) (Reply, error) {
	out := Reply{Stop: StopDone}
	switch msg.StopReason {
	case anthropic.BetaStopReasonToolUse:
		out.Stop = StopTools
	case anthropic.BetaStopReasonMaxTokens, anthropic.BetaStopReasonModelContextWindowExceeded:
		out.Stop = StopLength
	case anthropic.BetaStopReasonRefusal:
		out.Stop = StopRefused
	}

	// A model that took over after a refusal starts behind the last "fallback"
	// block. Thinking and calls before it are not part of the conversation.
	from := 0
	for i, b := range msg.Content {
		if b.Type == "fallback" {
			from = i
		}
	}
	raw, err := json.Marshal(msg.ToParam())
	if err != nil {
		return Reply{}, fmt.Errorf("encode answer of claude: %w", err)
	}
	var native struct {
		Role    string            `json:"role"`
		Content []json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &native); err != nil || len(native.Content) != len(msg.Content) {
		return Reply{}, fmt.Errorf("answer of claude has %d blocks, %d to send back: %w", len(msg.Content), len(native.Content), err)
	}
	keep := native.Content[:0]
	var text []string
	for i, b := range msg.Content {
		left := i < from
		switch b.Type {
		case "text":
			if b.Text == "" { // cannot be sent back
				continue
			}
			text = append(text, b.Text)
		case "tool_use":
			if !left {
				out.Calls = append(out.Calls, Call{ID: b.ID, Name: b.Name, Args: b.Input})
			}
		}
		if left && b.Type != "text" && b.Type != "fallback" {
			continue
		}
		keep = append(keep, native.Content[i])
	}
	out.Text = strings.Join(text, "\n\n")
	native.Content = keep
	if len(keep) > 0 {
		if out.Native, err = json.Marshal(native); err != nil {
			return Reply{}, fmt.Errorf("encode answer of claude: %w", err)
		}
	}
	return out, nil
}

func claudeError(ctx context.Context, err error, token string) error {
	var api *anthropic.Error
	if !errors.As(err, &api) {
		return unreachable(ctx, claudeName, err)
	}
	status := api.StatusCode
	switch api.Type() { // an error in the middle of a stream comes with status 200
	case anthropic.ErrorTypeOverloadedError, anthropic.ErrorTypeAPIError, anthropic.ErrorTypeTimeoutError:
		status = max(status, http.StatusInternalServerError)
	case anthropic.ErrorTypeRateLimitError:
		status = http.StatusTooManyRequests
	case anthropic.ErrorTypeAuthenticationError:
		status = http.StatusUnauthorized
	case anthropic.ErrorTypeBillingError:
		status = http.StatusPaymentRequired
	}
	return failure(claudeName, status, api.Message, token)
}
