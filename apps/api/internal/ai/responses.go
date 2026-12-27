package ai

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The Responses API of OpenAI, which OpenRouter has too. The items of an answer
// are kept and sent back as they came, so there is no SDK in between.

const (
	openAIAPI     = "https://api.openai.com"
	openRouterAPI = "https://openrouter.ai"
	// The models that are suggested first.
	openAIDefault     = "gpt-6.2-sol"
	openRouterDefault = "anthropic/claude-opus-5.6"

	toolGroup    = "bichon"
	maxErrorBody = 64 << 10
	maxModelList = 16 << 20
	maxEvent     = 32 << 20 // one event can hold a whole answer
	maxTries     = 3
	maxRetryWait = 20 * time.Second
)

var (
	// OpenAI lists everything it has. These models chat and use tools.
	openAIChat   = regexp.MustCompile(`^(?:gpt-(?:[5-9]|\d\d)|o\d)`)
	openAIOther  = regexp.MustCompile(`chat|search|audio|image|realtime|transcribe|tts|deep-research|-\d{4}-\d{2}-\d{2}$`)
	openAISmall  = regexp.MustCompile(`mini|nano|luna`)
	statusInCode = regexp.MustCompile(`^[45]\d\d$`)
)

// Responses is a provider that has the Responses API.
type Responses struct {
	name   string
	api    string // the address with the version
	http   *http.Client
	group  bool // tools have to be in a group
	ids    bool // an answer that was cut off needs an id to be sent back
	models func(ctx context.Context, token string) ([]Model, error)
}

// NewOpenAI returns the client for OpenAI with an API key. baseURL is empty except in tests.
func NewOpenAI(baseURL string) *Responses {
	c := &Responses{name: "OpenAI", api: cmp.Or(baseURL, openAIAPI) + "/v1", http: httpClient()}
	c.models = c.openAIModels
	return c
}

// Models implements Client.
func (c *Responses) Models(ctx context.Context, token string) ([]Model, error) {
	return c.models(ctx, token)
}

func (c *Responses) openAIModels(ctx context.Context, token string) ([]Model, error) {
	var list struct {
		Data []struct {
			ID      string `json:"id"`
			Created int64  `json:"created"`
		} `json:"data"`
	}
	if err := c.get(ctx, token, c.api+"/models", &list); err != nil {
		return nil, err
	}
	slices.SortStableFunc(list.Data, func(a, b struct {
		ID      string `json:"id"`
		Created int64  `json:"created"`
	}) int {
		return cmp.Or(cmp.Compare(btoi(b.ID == openAIDefault), btoi(a.ID == openAIDefault)),
			cmp.Compare(btoi(openAISmall.MatchString(a.ID)), btoi(openAISmall.MatchString(b.ID))),
			cmp.Compare(b.Created, a.Created), cmp.Compare(a.ID, b.ID))
	})
	var out []Model
	for _, m := range list.Data {
		if openAIChat.MatchString(m.ID) && !openAIOther.MatchString(m.ID) {
			out = append(out, Model{ID: m.ID, Name: m.ID})
		}
	}
	return out, nil
}

// get reads a JSON document of the provider into v.
func (c *Responses) get(ctx context.Context, token, address string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return fmt.Errorf("request to %s: %w", c.name, err)
	}
	resp, err := c.send(req, token)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxModelList))
	if err != nil {
		return unreachable(ctx, c.name, err)
	}
	if json.Unmarshal(b, v) != nil {
		return &Error{Kind: Unavailable, Message: "The answer of " + c.name + " could not be read. Try again."}
	}
	return nil
}

// send sends a request, and again after a short time if the provider is busy. The
// response has status 200.
func (c *Responses) send(req *http.Request, token string) (*http.Response, error) {
	ctx := req.Context()
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for try := 1; ; try++ {
		if try > 1 && req.GetBody != nil {
			var err error
			if req.Body, err = req.GetBody(); err != nil {
				return nil, fmt.Errorf("repeat request to %s: %w", c.name, err)
			}
		}
		resp, err := c.http.Do(req) //nolint:gosec // the address of the provider is fixed
		if err != nil {
			return nil, unreachable(ctx, c.name, err)
		}
		if resp.StatusCode == http.StatusOK {
			return resp, nil
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		_ = resp.Body.Close()
		code, detail := errorOf(body)
		problem, final := c.problem(resp.StatusCode, code, detail, token)
		wait, ok := retryWait(resp.Header.Get("Retry-After"), try)
		if final || !ok {
			return nil, problem
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}

func retryWait(after string, try int) (time.Duration, bool) {
	wait := time.Second << (2 * (try - 1)) // 1, 4 seconds
	if s, err := strconv.ParseFloat(after, 64); err == nil && s >= 0 {
		wait = time.Duration(min(s, 3600) * float64(time.Second))
	}
	return wait, try < maxTries && wait <= maxRetryWait
}

// apiProblem is an error as the providers describe it. OpenRouter has numbers as codes.
type apiProblem struct {
	Code    any    `json:"code"`
	Message string `json:"message"`
}

func (p apiProblem) code() string {
	if f, ok := p.Code.(float64); ok {
		return strconv.Itoa(int(f))
	}
	s, _ := p.Code.(string)
	return s
}

// errorOf reads the body of an error response.
func errorOf(body []byte) (code, detail string) {
	var b struct {
		Error  json.RawMessage `json:"error"`
		Detail any             `json:"detail"` // from the gate in front of the API
	}
	if json.Unmarshal(body, &b) != nil {
		return "", ""
	}
	var p apiProblem
	if json.Unmarshal(b.Error, &p) == nil && (p.Message != "" || p.Code != nil) {
		return p.code(), p.Message
	}
	detail, _ = b.Detail.(string)
	return "", detail
}

// problem describes an error. final is true if asking again cannot help. status is
// 200 if the error came in the middle of an answer.
func (c *Responses) problem(status int, code, detail, token string) (_ *Error, final bool) {
	switch code {
	case "subscription_sharing_usage_limit_exceeded":
		return &Error{Kind: Limited, Message: "The limit of your ChatGPT plan, or the limit you set for this app, is reached. Manage usage shows which one."}, true
	case "subscription_sharing_user_not_eligible":
		return &Error{Kind: Rejected, Message: "Your ChatGPT plan or workspace does not allow the use in other apps."}, true
	case "insufficient_quota":
		status = http.StatusPaymentRequired
	case "context_length_exceeded":
		status, detail = http.StatusRequestEntityTooLarge, ""
	case "rate_limit_exceeded":
		status = http.StatusTooManyRequests
	case "invalid_api_key", "subscription_sharing_invalid_user":
		status = http.StatusUnauthorized
	default:
		if status == http.StatusOK {
			if status = http.StatusInternalServerError; statusInCode.MatchString(code) {
				status, _ = strconv.Atoi(code)
			}
		}
	}
	return failure(c.name, status, detail, token), status != http.StatusTooManyRequests && status < http.StatusInternalServerError
}

// --- answers ------------------------------------------------------------

type responsesRequest struct {
	Model        string `json:"model"`
	Instructions string `json:"instructions"`
	Input        []any  `json:"input"`
	Tools        []any  `json:"tools,omitempty"`
	Store        bool   `json:"store"`
	Stream       bool   `json:"stream"`
}

type responsesTool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
	Strict      bool            `json:"strict"` // it would make every argument required
}

// request writes a request. A plan of ChatGPT refuses most of the other settings.
func (c *Responses) request(r Request) (responsesRequest, error) {
	out := responsesRequest{Model: r.Model, Instructions: r.System, Stream: true}
	for _, t := range r.Tools {
		out.Tools = append(out.Tools, responsesTool{Type: "function", Name: t.Name, Description: t.Description, Parameters: t.Schema})
	}
	if c.group && len(out.Tools) > 0 {
		out.Tools = []any{map[string]any{"type": "namespace", "name": toolGroup,
			"description": "Saved API requests and automation tests of the app Bichon Test.", "tools": out.Tools}}
	}
	for i, m := range r.Messages {
		switch {
		case len(m.Native) > 0:
			var items []json.RawMessage
			if err := json.Unmarshal(m.Native, &items); err != nil {
				return out, fmt.Errorf("answer %d of %s: %w", i, c.name, err)
			}
			for _, item := range items {
				out.Input = append(out.Input, item)
			}
		case len(m.Results) > 0:
			for _, res := range m.Results {
				text := res.Text
				if res.IsError {
					text = "Error: " + text
				}
				out.Input = append(out.Input, map[string]any{"type": "function_call_output", "call_id": res.CallID, "output": text})
			}
		case m.User != "":
			out.Input = append(out.Input, map[string]any{"type": "message", "role": "user",
				"content": []any{map[string]any{"type": "input_text", "text": m.User}}})
		case m.Text != "" && c.ids:
			out.Input = append(out.Input, map[string]any{"type": "message", "role": "assistant", "id": fmt.Sprintf("msg_%d", i), "status": "completed",
				"content": []any{map[string]any{"type": "output_text", "text": m.Text, "annotations": []any{}}}})
		case m.Text != "": // an id that OpenAI does not know could be refused
			out.Input = append(out.Input, map[string]any{"type": "message", "role": "assistant", "content": m.Text})
		}
	}
	return out, nil
}

// responsesEvent is an event of a stream.
type responsesEvent struct {
	Type        string          `json:"type"`
	Delta       json.RawMessage `json:"delta"` // text, except in events that are not used
	OutputIndex int             `json:"output_index"`
	Item        json.RawMessage `json:"item"`
	Response    struct {
		Status            string            `json:"status"`
		Output            []json.RawMessage `json:"output"`
		Error             *apiProblem       `json:"error"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
	} `json:"response"`
	apiProblem                 // of an "error" event
	Error      json.RawMessage `json:"error"`
}

// Reply implements Client.
func (c *Responses) Reply(ctx context.Context, token string, r Request, on func(Event)) (Reply, error) {
	in, err := c.request(r)
	if err != nil {
		return Reply{}, err
	}
	body, err := json.Marshal(in)
	if err != nil {
		return Reply{}, fmt.Errorf("encode request to %s: %w", c.name, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.api+"/responses", bytes.NewReader(body))
	if err != nil {
		return Reply{}, fmt.Errorf("request to %s: %w", c.name, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	resp, err := c.send(req, token)
	if err != nil {
		return Reply{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	items := map[int]json.RawMessage{}
	speaking := -1 // the message that is being written
	for data, err := range serverEvents(resp.Body) {
		if err != nil {
			return Reply{}, unreachable(ctx, c.name, err)
		}
		var e responsesEvent
		if json.Unmarshal(data, &e) != nil {
			continue // the end mark "[DONE]"
		}
		switch e.Type {
		case "response.output_text.delta", "response.refusal.delta":
			var text string
			if json.Unmarshal(e.Delta, &text) != nil || text == "" {
				continue
			}
			if speaking >= 0 && speaking != e.OutputIndex {
				text = "\n\n" + text
			}
			speaking = e.OutputIndex
			on(Event{Text: text})
		case "response.output_item.done":
			items[e.OutputIndex] = e.Item
		case "response.completed", "response.done", "response.incomplete", "response.failed":
			output := e.Response.Output
			if len(items) > 0 { // a plan of ChatGPT leaves the output of the last event empty
				output = output[:0:0]
				for _, i := range slices.Sorted(maps.Keys(items)) {
					output = append(output, items[i])
				}
			}
			if p := e.Response.Error; p != nil {
				problem, _ := c.problem(http.StatusOK, p.code(), p.Message, token)
				return Reply{}, problem
			}
			if e.Response.Status == "failed" || e.Type == "response.failed" {
				problem, _ := c.problem(http.StatusOK, "", "", token)
				return Reply{}, problem
			}
			reason := ""
			if e.Response.IncompleteDetails != nil {
				reason = e.Response.IncompleteDetails.Reason
			}
			return responsesReply(output, e.Type == "response.incomplete" || e.Response.Status == "incomplete", reason)
		case "error":
			p := e.apiProblem
			if len(e.Error) > 0 {
				_ = json.Unmarshal(e.Error, &p)
			}
			problem, _ := c.problem(http.StatusOK, p.code(), p.Message, token)
			return Reply{}, problem
		}
	}
	return Reply{}, unreachable(ctx, c.name, io.ErrUnexpectedEOF)
}

// serverEvents reads the data of the events of a stream.
func serverEvents(r io.Reader) func(yield func([]byte, error) bool) {
	return func(yield func([]byte, error) bool) {
		lines := bufio.NewScanner(r)
		lines.Buffer(make([]byte, 0, 64<<10), maxEvent)
		var data []byte
		for lines.Scan() {
			line := lines.Bytes()
			if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
				if len(data) > 0 {
					data = append(data, '\n')
				}
				data = append(data, bytes.TrimPrefix(value, []byte(" "))...)
			}
			if len(line) == 0 && len(data) > 0 {
				if !yield(data, nil) {
					return
				}
				data = data[:0:0]
			}
		}
		if err := lines.Err(); err != nil {
			yield(nil, err)
			return
		}
		if len(data) > 0 {
			yield(data, nil)
		}
	}
}

func responsesReply(items []json.RawMessage, incomplete bool, reason string) (Reply, error) {
	out := Reply{Stop: StopDone}
	var text []string
	refused := reason == "content_filter"
	for _, raw := range items {
		var item struct {
			Type    string `json:"type"`
			Content []struct {
				Type    string `json:"type"`
				Text    string `json:"text"`
				Refusal string `json:"refusal"`
			} `json:"content"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return Reply{}, errors.New("an item of the answer cannot be read") // the error could quote it
		}
		switch item.Type {
		case "message":
			var parts strings.Builder
			for _, p := range item.Content {
				refused = refused || p.Type == "refusal"
				parts.WriteString(p.Text + p.Refusal)
			}
			if parts.Len() > 0 {
				text = append(text, parts.String())
			}
		case "function_call":
			// The group is a field of its own, but it may also be in the name.
			name := strings.TrimLeft(strings.TrimPrefix(item.Name, toolGroup+"."), ".")
			out.Calls = append(out.Calls, Call{ID: item.CallID, Name: name, Args: json.RawMessage(cmp.Or(item.Arguments, "{}"))})
		}
	}
	out.Text = strings.Join(text, "\n\n")
	switch {
	case refused:
		return Reply{Text: out.Text, Stop: StopRefused}, nil
	case incomplete:
		// Its last item may be cut off, and then it cannot be sent back.
		return Reply{Text: out.Text, Stop: StopLength}, nil
	case len(out.Calls) > 0:
		out.Stop = StopTools
	}
	if len(items) > 0 {
		var err error
		if out.Native, err = json.Marshal(items); err != nil {
			return Reply{}, fmt.Errorf("encode answer: %w", err)
		}
	}
	return out, nil
}
