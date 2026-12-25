package mcpserver

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// The types in this file are what an AI reads and writes. They differ from the
// domain types where those are awkward to write (enabled is true by default) or
// must not be shown (credentials, file contents, scripts).

type pair struct {
	Key     string `json:"key"`
	Value   string `json:"value,omitempty"`
	Enabled *bool  `json:"enabled,omitempty" jsonschema:"false keeps the entry without sending it; default true"`
}

type formField struct {
	Key         string `json:"key"`
	Value       string `json:"value,omitempty"`
	Enabled     *bool  `json:"enabled,omitempty" jsonschema:"default true"`
	Type        string `json:"type,omitempty" jsonschema:"text (default) or file; the person chooses the file itself in the app"`
	FileName    string `json:"fileName,omitempty"`
	ContentType string `json:"contentType,omitempty"`
}

type graphQL struct {
	Query         string `json:"query"`
	Variables     string `json:"variables,omitempty" jsonschema:"a JSON object as text"`
	OperationName string `json:"operationName,omitempty"`
}

type wsMatch struct {
	Type   string `json:"type" jsonschema:"contains, regex or jsonpath_equals"`
	Value  string `json:"value,omitempty"`
	Path   string `json:"path,omitempty"`
	Equals any    `json:"equals,omitempty"`
}

type wsStep struct {
	Type        string   `json:"type" jsonschema:"send, expect, wait, ping or close"`
	PayloadType string   `json:"payloadType,omitempty" jsonschema:"text or json, for send"`
	Payload     string   `json:"payload,omitempty"`
	Match       *wsMatch `json:"match,omitempty" jsonschema:"the message an expect step waits for"`
	TimeoutMs   int      `json:"timeoutMs,omitempty"`
	DurationMs  int      `json:"durationMs,omitempty"`
}

type webSocket struct {
	Subprotocols []string `json:"subprotocols,omitempty"`
	Steps        []wsStep `json:"steps"`
}

type check struct {
	Type     string `json:"type" jsonschema:"status_in (statuses), status_range (min, max), response_time_lt (maxMs), body_contains (contains), jsonpath_equals (path, equals) or graphql_no_errors"`
	Name     string `json:"name,omitempty"`
	Statuses []int  `json:"statuses,omitempty"`
	Min      int    `json:"min,omitempty"`
	Max      int    `json:"max,omitempty"`
	MaxMs    int    `json:"maxMs,omitempty"`
	Contains string `json:"contains,omitempty"`
	Path     string `json:"path,omitempty"`
	Equals   any    `json:"equals,omitempty"`
}

// optionalFields are the fields of a request besides its name and URL. A field
// that is left out keeps its value (update) or gets the default (create).
type optionalFields struct {
	Protocol      *string     `json:"protocol,omitempty" jsonschema:"rest (default), graphql or websocket"`
	Method        *string     `json:"method,omitempty" jsonschema:"GET (default), POST, PUT, PATCH, DELETE, HEAD or OPTIONS; only for rest"`
	QueryParams   []pair      `json:"queryParams,omitempty" jsonschema:"replaces the whole list"`
	Headers       []pair      `json:"headers,omitempty" jsonschema:"replaces the whole list; Content-Type is set by the body type"`
	Cookies       []pair      `json:"cookies,omitempty" jsonschema:"replaces the whole list"`
	BodyType      *string     `json:"bodyType,omitempty" jsonschema:"none, json, raw, form_urlencoded, multipart or binary (base64); chosen from body or form if left out"`
	Body          *string     `json:"body,omitempty" jsonschema:"the body as text; for json an example that the API accepts"`
	Form          []formField `json:"form,omitempty" jsonschema:"the fields of a form_urlencoded or multipart body; replaces the whole list"`
	GraphQL       *graphQL    `json:"graphql,omitempty"`
	WebSocket     *webSocket  `json:"websocket,omitempty"`
	Checks        []check     `json:"checks,omitempty" jsonschema:"what a good response looks like; replaces the whole list"`
	TimeoutMs     *int        `json:"timeoutMs,omitempty" jsonschema:"default 30000"`
	AuthMode      *string     `json:"authMode,omitempty" jsonschema:"inherit (default: the auth of the collection), none or profile"`
	AuthProfileID *uint64     `json:"authProfileId,omitempty" jsonschema:"an id from list_auth_profiles; with authMode profile"`
}

func enabled(b *bool) bool { return b == nil || *b }

// disabled returns the pointer that shows a disabled entry; enabled ones need none.
func disabled(on bool) *bool {
	if on {
		return nil
	}
	return &on
}

func hiddenError(field string) error {
	return domain.Invalid(field, "contains %s, which stands for a credential you were not shown. Leave the field out to keep what is stored, or write a variable such as {{token}} instead", hiddenMark)
}

// apply changes spec, whose fields hold what is stored (or the defaults).
func (f *optionalFields) apply(spec *domain.RequestSpec) error {
	var v domain.Validator
	set := func(field string, dst *string, text *string, put func(text, stored string) (string, bool)) {
		if text == nil {
			return
		}
		out, ok := put(*text, *dst)
		if !ok {
			v.Merge("", hiddenError(field))
			return
		}
		*dst = out
	}
	text := func(hide func(string) string) func(string, string) (string, bool) {
		return func(s, stored string) (string, bool) { return restore(s, stored, hide) }
	}

	if f.Protocol != nil {
		spec.Protocol = domain.Protocol(strings.ToLower(*f.Protocol))
	}
	if f.Method != nil {
		spec.Method = *f.Method
	}
	for _, l := range []struct {
		field string
		in    []pair
		dst   *[]domain.KV
	}{{"queryParams", f.QueryParams, &spec.QueryParams}, {"headers", f.Headers, &spec.Headers}, {"cookies", f.Cookies, &spec.Cookies}} {
		if l.in != nil {
			v.Merge("", applyPairs(l.field, l.in, l.dst))
		}
	}

	f.applyBodyType(spec)
	if f.Body != nil {
		body := ""
		if spec.Body != nil {
			body = *spec.Body
		}
		set("body", &body, f.Body, restoreJSON)
		spec.Body = &body
	}
	if f.Form != nil {
		v.Merge("", applyForm(f.Form, &spec.Form))
	}
	if g := f.GraphQL; g != nil {
		if spec.GraphQL == nil {
			spec.GraphQL = &domain.GraphQL{}
		}
		set("graphql.query", &spec.GraphQL.Query, &g.Query, text(hideGraphQL))
		set("graphql.variables", &spec.GraphQL.Variables, &g.Variables, restoreJSON)
		spec.GraphQL.OperationName = g.OperationName
	}
	if f.WebSocket != nil {
		v.Merge("", applyWebSocket(f.WebSocket, spec))
	}
	if f.Checks != nil {
		v.Merge("", applyChecks(f.Checks, &spec.Checks))
	}
	if f.TimeoutMs != nil {
		spec.Settings.TimeoutMs = *f.TimeoutMs
	}
	if f.AuthMode != nil {
		spec.AuthMode = domain.AuthMode(*f.AuthMode)
	} else if f.AuthProfileID != nil {
		spec.AuthMode = domain.AuthModeProfile
	}
	if f.AuthProfileID != nil {
		spec.AuthProfileID = f.AuthProfileID
	}
	return v.Err()
}

func (f *optionalFields) applyBodyType(spec *domain.RequestSpec) {
	isForm := spec.BodyType == domain.BodyFormURLEncoded || spec.BodyType == domain.BodyMultipart
	switch {
	case f.BodyType != nil:
		spec.BodyType = domain.BodyType(*f.BodyType)
	case f.Form != nil && !isForm:
		spec.BodyType = domain.BodyFormURLEncoded
		if slices.ContainsFunc(f.Form, func(x formField) bool { return x.Type == "file" }) {
			spec.BodyType = domain.BodyMultipart
		}
	case f.Body != nil && (isForm || spec.BodyType == domain.BodyNone || spec.BodyType == ""):
		spec.BodyType = domain.BodyRaw
		if _, ok := rewriteJSON(*f.Body, func(v jsonValue) string { return v.text }); ok {
			spec.BodyType = domain.BodyJSON
		}
	}
}

func applyPairs(field string, in []pair, dst *[]domain.KV) error {
	stored, out := *dst, make([]domain.KV, len(in))
	for i, p := range in {
		if strings.Contains(p.Value, hiddenMark) {
			value, ok := onlyValue(stored, func(kv domain.KV) (string, bool) {
				return kv.Value, strings.EqualFold(kv.Key, p.Key) && hideValue(kv.Key, kv.Value) == p.Value
			})
			if !ok {
				return hiddenError(fmt.Sprintf("%s[%d].value", field, i))
			}
			p.Value = value
		}
		out[i] = domain.KV{Key: p.Key, Value: p.Value, Enabled: enabled(p.Enabled)}
	}
	*dst = out
	return nil
}

func applyForm(in []formField, dst *[]domain.FormField) error {
	stored, out := *dst, make([]domain.FormField, len(in))
	for i, p := range in {
		f := domain.FormField{Key: p.Key, Value: p.Value, Enabled: enabled(p.Enabled), Type: p.Type, FileName: p.FileName, ContentType: p.ContentType}
		if f.Type == "" {
			f.Type = "text"
		}
		if f.Type == "file" {
			f.ContentBase64, _ = onlyValue(stored, func(s domain.FormField) (string, bool) {
				return s.ContentBase64, s.Type == "file" && s.Key == f.Key && s.FileName == f.FileName
			})
		}
		if strings.Contains(p.Value, hiddenMark) {
			value, ok := onlyValue(stored, func(s domain.FormField) (string, bool) {
				return s.Value, s.Key == p.Key && hideValue(s.Key, s.Value) == p.Value
			})
			if !ok {
				return hiddenError(fmt.Sprintf("form[%d].value", i))
			}
			f.Value = value
		}
		out[i] = f
	}
	*dst = out
	return nil
}

func applyWebSocket(in *webSocket, spec *domain.RequestSpec) error {
	stored := domain.WSConfig{SessionMode: "steps"}
	if spec.WS != nil {
		stored = *spec.WS
	}
	out := domain.WSConfig{SessionMode: stored.SessionMode, Hold: stored.Hold, Subprotocols: []string{}, Steps: make([]domain.WSStep, len(in.Steps))}
	for i, p := range in.Subprotocols {
		if strings.Contains(p, hiddenMark) {
			var ok bool
			if p, ok = onlyValue(stored.Subprotocols, func(s string) (string, bool) { return s, hideText(s) != s }); !ok {
				return hiddenError(fmt.Sprintf("websocket.subprotocols[%d]", i))
			}
		}
		out.Subprotocols = append(out.Subprotocols, p)
	}
	for i, s := range in.Steps {
		field := fmt.Sprintf("websocket.steps[%d]", i)
		step := domain.WSStep{Type: s.Type, PayloadType: s.PayloadType, Payload: s.Payload, TimeoutMs: s.TimeoutMs, DurationMs: s.DurationMs}
		if strings.Contains(s.Payload, hiddenMark) {
			var ok bool
			if step.Payload, ok = onlyValue(stored.Steps, func(o domain.WSStep) (string, bool) { return o.Payload, hideJSON(o.Payload) == s.Payload }); !ok {
				return hiddenError(field + ".payload")
			}
		}
		if s.Match != nil {
			equals, err := rawJSON(field+".match.equals", s.Match.Equals)
			if err != nil {
				return err
			}
			if strings.Contains(s.Match.Value+string(equals), hiddenMark) {
				return hiddenError(field + ".match")
			}
			step.Match = &domain.WSMatch{Type: s.Match.Type, Value: s.Match.Value, Path: s.Match.Path, Equals: equals}
		}
		out.Steps[i] = step
	}
	spec.WS = &out
	return nil
}

func applyChecks(in []check, dst *[]domain.Check) error {
	stored, out := *dst, make([]domain.Check, len(in))
	for i, c := range in {
		field := fmt.Sprintf("checks[%d]", i)
		equals, err := rawJSON(field+".equals", c.Equals)
		if err != nil {
			return err
		}
		if strings.Contains(c.Contains+string(equals), hiddenMark) {
			at := slices.IndexFunc(stored, func(s domain.Check) bool { return s.Type == c.Type && s.Path == c.Path && s.Name == c.Name })
			if at < 0 {
				return hiddenError(field)
			}
			c.Contains, equals = stored[at].Contains, stored[at].Equals
		}
		out[i] = domain.Check{Type: c.Type, Name: c.Name, Statuses: c.Statuses, Min: c.Min, Max: c.Max, MaxMs: c.MaxMs, Contains: c.Contains, Path: c.Path, Equals: equals}
	}
	*dst = out
	return nil
}

func rawJSON(field string, v any) (json.RawMessage, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, domain.Invalid(field, "must be a JSON value")
	}
	return b, nil
}

// --- reading ------------------------------------------------------------

// maxShownText bounds a body or query in a result: an AI pays for every
// character it reads.
const maxShownText = 20_000

func shorten(s string) string {
	if len(s) <= maxShownText {
		return s
	}
	// The mark makes sure that a shortened text is never written back.
	return strings.ToValidUTF8(s[:maxShownText], "") + "\n" + hiddenMark + " the text has " + strconv.Itoa(len(s)) + " bytes; the rest is not shown"
}

type requestView struct {
	ID           uint64 `json:"id"`
	CollectionID uint64 `json:"collectionId"`
	Name         string `json:"name"`
	URL          string `json:"url"`
	optionalFields
	Notes []string `json:"notes,omitempty"`
	// Credentials lists the fields that hold a credential as plain text.
	Credentials []string `json:"credentials,omitempty"`
}

// view describes a request without its credentials.
func view(r domain.Request) requestView {
	out := requestView{ID: r.ID, CollectionID: r.CollectionID, Name: r.Name, URL: hideURL(r.URL)}
	hidden := func(field, shown, stored string) string {
		if shown != stored && !slices.Contains(out.Credentials, field) {
			out.Credentials = append(out.Credentials, field)
		}
		return shown
	}
	hidden("url", out.URL, r.URL)
	pairs := func(field string, kvs []domain.KV) []pair {
		var ps []pair
		for _, kv := range kvs {
			ps = append(ps, pair{Key: kv.Key, Value: hidden(field+" "+kv.Key, hideValue(kv.Key, kv.Value), kv.Value), Enabled: disabled(kv.Enabled)})
		}
		return ps
	}
	protocol, method, bodyType, authMode := string(r.Protocol), r.Method, string(r.BodyType), string(r.AuthMode)
	out.optionalFields = optionalFields{
		Protocol: &protocol, Method: &method, BodyType: &bodyType, AuthMode: &authMode, AuthProfileID: r.AuthProfileID,
		QueryParams: pairs("queryParams", r.QueryParams), Headers: pairs("headers", r.Headers), Cookies: pairs("cookies", r.Cookies),
		TimeoutMs: &r.Settings.TimeoutMs,
	}
	if r.Body != nil {
		if r.BodyType == domain.BodyBinary {
			out.Notes = append(out.Notes, "The body is a file, which is not shown.")
		} else {
			body := shorten(hidden("body", hideJSON(*r.Body), *r.Body))
			out.Body = &body
		}
	}
	for _, f := range r.Form {
		out.Form = append(out.Form, formField{Key: f.Key, Value: hidden("form "+f.Key, hideValue(f.Key, f.Value), f.Value),
			Enabled: disabled(f.Enabled), Type: f.Type, FileName: f.FileName, ContentType: f.ContentType})
	}
	if g := r.GraphQL; g != nil {
		out.GraphQL = &graphQL{OperationName: g.OperationName,
			Query:     shorten(hidden("graphql.query", hideGraphQL(g.Query), g.Query)),
			Variables: shorten(hidden("graphql.variables", hideJSON(g.Variables), g.Variables))}
	}
	if r.WS != nil {
		out.WebSocket = viewWebSocket(r.WS, hidden)
		if r.WS.Hold != nil {
			out.Notes = append(out.Notes, "After the steps the connection is held open; that part is set in the app.")
		}
	}
	for _, c := range r.Checks {
		out.Checks = append(out.Checks, check{Type: c.Type, Name: c.Name, Statuses: c.Statuses, Min: c.Min, Max: c.Max, MaxMs: c.MaxMs, Path: c.Path,
			Contains: hidden("checks", hideText(c.Contains), c.Contains), Equals: hideEquals(c.Path, c.Equals, hidden)})
	}
	if r.HooksScript != nil || r.FileScript != nil {
		out.Notes = append(out.Notes, "The request has a script, which can only be seen and changed in the app.")
	}
	return out
}

func viewWebSocket(ws *domain.WSConfig, hidden func(field, shown, stored string) string) *webSocket {
	out := &webSocket{Steps: []wsStep{}}
	for _, p := range ws.Subprotocols {
		out.Subprotocols = append(out.Subprotocols, hidden("websocket.subprotocols", hideText(p), p))
	}
	for _, s := range ws.Steps {
		step := wsStep{Type: s.Type, PayloadType: s.PayloadType, Payload: hidden("websocket.steps", hideJSON(s.Payload), s.Payload), TimeoutMs: s.TimeoutMs, DurationMs: s.DurationMs}
		if m := s.Match; m != nil {
			step.Match = &wsMatch{Type: m.Type, Value: hidden("websocket.steps", hideText(m.Value), m.Value), Path: m.Path, Equals: hideEquals(m.Path, m.Equals, hidden)}
		}
		out.Steps = append(out.Steps, step)
	}
	return out
}

// hideEquals returns the expected value of a check; path is where it is found.
func hideEquals(path string, raw json.RawMessage, hidden func(field, shown, stored string) string) any {
	if len(raw) == 0 {
		return nil
	}
	shown := hidden("checks", hideJSON(string(raw)), string(raw))
	if isCredentialName(path) {
		return hidden("checks", hiddenMark, "")
	}
	var v any
	if json.Unmarshal([]byte(shown), &v) != nil {
		return hiddenMark
	}
	return v
}
