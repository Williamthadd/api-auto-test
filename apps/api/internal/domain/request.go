package domain

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Protocol of a request definition.
type Protocol string

// Supported protocols.
const (
	ProtocolREST      Protocol = "rest"
	ProtocolGraphQL   Protocol = "graphql"
	ProtocolWebSocket Protocol = "websocket"
)

// Methods are the supported HTTP methods.
var Methods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}

// BodyType selects how Body / Form are sent.
type BodyType string

// Body types.
const (
	BodyNone           BodyType = "none"
	BodyJSON           BodyType = "json"
	BodyRaw            BodyType = "raw"
	BodyFormURLEncoded BodyType = "form_urlencoded"
	BodyMultipart      BodyType = "multipart"
	BodyBinary         BodyType = "binary" // Body holds base64
)

// AuthMode selects the auth applied to a request.
type AuthMode string

// Auth modes: inherit from the nearest collection with a profile, none, or a specific profile.
const (
	AuthModeInherit AuthMode = "inherit"
	AuthModeNone    AuthMode = "none"
	AuthModeProfile AuthMode = "profile"
)

// FormField is one form_urlencoded or multipart field. Files are small and
// inlined as base64 (multipart only).
type FormField struct {
	Key           string `json:"key"`
	Value         string `json:"value,omitempty"`
	Enabled       bool   `json:"enabled"`
	Type          string `json:"type"` // "text" | "file"
	FileName      string `json:"fileName,omitempty"`
	ContentType   string `json:"contentType,omitempty"`
	ContentBase64 string `json:"contentBase64,omitempty"`
}

// GraphQL holds the GraphQL operation of a graphql request.
type GraphQL struct {
	Query         string `json:"query"`
	Variables     string `json:"variables"` // JSON text; may contain {{templates}}
	OperationName string `json:"operationName"`
}

// Check is an assertion evaluated on every response.
type Check struct {
	Type     string          `json:"type"`
	Name     string          `json:"name,omitempty"`
	Statuses []int           `json:"statuses,omitempty"` // status_in
	Min      int             `json:"min,omitempty"`      // status_range
	Max      int             `json:"max,omitempty"`      // status_range
	MaxMs    int             `json:"maxMs,omitempty"`    // response_time_lt
	Contains string          `json:"contains,omitempty"` // body_contains
	Path     string          `json:"path,omitempty"`     // jsonpath_equals
	Equals   json.RawMessage `json:"equals,omitempty"`   // jsonpath_equals
}

// Check types.
const (
	CheckStatusIn        = "status_in"
	CheckStatusRange     = "status_range"
	CheckResponseTimeLT  = "response_time_lt"
	CheckBodyContains    = "body_contains"
	CheckJSONPathEquals  = "jsonpath_equals"
	CheckGraphQLNoErrors = "graphql_no_errors"
)

// RequestSettings are per-request transport options.
type RequestSettings struct {
	TimeoutMs       int    `json:"timeoutMs"`
	FollowRedirects bool   `json:"followRedirects"`
	MaxRedirects    int    `json:"maxRedirects"`
	GraphQLMethod   string `json:"graphqlMethod"` // POST | GET (queries only)
}

// DefaultRequestSettings are applied to absent settings fields.
func DefaultRequestSettings() RequestSettings {
	return RequestSettings{TimeoutMs: 30_000, FollowRedirects: true, MaxRedirects: 10, GraphQLMethod: "POST"}
}

// UnmarshalJSON fills absent fields with defaults.
func (s *RequestSettings) UnmarshalJSON(b []byte) error {
	type plain RequestSettings
	p := plain(DefaultRequestSettings())
	if err := strictUnmarshal(b, &p); err != nil {
		return err
	}
	*s = RequestSettings(p)
	return nil
}

// WSConfig describes a WebSocket session.
type WSConfig struct {
	Subprotocols []string `json:"subprotocols"`
	// SessionMode "steps" runs Steps once per iteration; "hold" runs Steps,
	// then keeps the connection open for Hold.Seconds sending Hold's payload.
	SessionMode string   `json:"sessionMode"`
	Steps       []WSStep `json:"steps"`
	Hold        *WSHold  `json:"hold,omitempty"`
}

// WSStep is one step of a WebSocket session.
type WSStep struct {
	Type        string   `json:"type"` // send | expect | wait | ping | close
	PayloadType string   `json:"payloadType,omitempty"`
	Payload     string   `json:"payload,omitempty"`
	Match       *WSMatch `json:"match,omitempty"`
	TimeoutMs   int      `json:"timeoutMs,omitempty"`
	DurationMs  int      `json:"durationMs,omitempty"`
}

// WSMatch selects the message an expect step waits for.
type WSMatch struct {
	Type   string          `json:"type"` // contains | regex | jsonpath_equals
	Value  string          `json:"value,omitempty"`
	Path   string          `json:"path,omitempty"`
	Equals json.RawMessage `json:"equals,omitempty"`
}

// WSHold configures hold mode.
type WSHold struct {
	Seconds     int    `json:"seconds"`
	EveryMs     int    `json:"everyMs"`
	PayloadType string `json:"payloadType"`
	Payload     string `json:"payload"`
}

// RequestSpec is the editable definition of a request.
type RequestSpec struct {
	Name            string          `json:"name"`
	Protocol        Protocol        `json:"protocol"`
	Method          string          `json:"method"`
	URL             string          `json:"url"`
	QueryParams     []KV            `json:"queryParams"`
	Headers         []KV            `json:"headers"`
	Cookies         []KV            `json:"cookies"`
	BodyType        BodyType        `json:"bodyType"`
	Body            *string         `json:"body"`
	Form            []FormField     `json:"form"`
	GraphQL         *GraphQL        `json:"graphql"`
	WS              *WSConfig       `json:"ws"`
	Checks          []Check         `json:"checks"`
	Settings        RequestSettings `json:"settings"`
	InsecureSkipTLS bool            `json:"insecureSkipTlsVerify"`
	AuthMode        AuthMode        `json:"authMode"`
	AuthProfileID   *uint64         `json:"authProfileId"`
	HooksScript     *string         `json:"hooksScript"`
	// FileScript builds request bodies from an uploaded file. It runs in the
	// user's browser, never on the server, so runs do not carry it.
	FileScript *FileScript `json:"fileScript"`
}

// FileScriptLanguage is the language of a FileScript.
type FileScriptLanguage string

// Languages a FileScript can be written in.
const (
	FileScriptPython     FileScriptLanguage = "python"
	FileScriptJavaScript FileScriptLanguage = "javascript"
)

// FileScript is the script that turns the rows of a file into request bodies.
type FileScript struct {
	Language FileScriptLanguage `json:"language"`
	Source   string             `json:"source"`
}

// Request is a stored request definition.
type Request struct {
	ID           uint64 `json:"id"`
	CollectionID uint64 `json:"collectionId"`
	SortOrder    int32  `json:"sortOrder"`
	RequestSpec
	Timestamps
}

// RequestSummary is the light form used in the collections tree.
type RequestSummary struct {
	ID           uint64   `json:"id"`
	CollectionID uint64   `json:"collectionId"`
	Name         string   `json:"name"`
	Protocol     Protocol `json:"protocol"`
	Method       string   `json:"method"`
	SortOrder    int32    `json:"sortOrder"`
}

// Normalize applies defaults and protocol-implied values so stored requests
// are canonical. Call before Validate.
func (r *RequestSpec) Normalize() {
	if r.Protocol == "" {
		r.Protocol = ProtocolREST
	}
	r.Method = strings.ToUpper(strings.TrimSpace(r.Method))
	if r.Method == "" {
		r.Method = "GET"
	}
	if r.BodyType == "" {
		r.BodyType = BodyNone
	}
	if r.AuthMode == "" {
		r.AuthMode = AuthModeInherit
	}
	if r.Settings == (RequestSettings{}) {
		r.Settings = DefaultRequestSettings()
	}
	r.Settings.GraphQLMethod = strings.ToUpper(r.Settings.GraphQLMethod)
	if r.Settings.GraphQLMethod == "" {
		r.Settings.GraphQLMethod = "POST"
	}
	r.Name = strings.TrimSpace(r.Name)
	r.URL = strings.TrimSpace(r.URL)

	switch r.Protocol {
	case ProtocolGraphQL:
		r.Method = r.Settings.GraphQLMethod
		r.BodyType, r.Body, r.Form, r.WS = BodyNone, nil, nil, nil
	case ProtocolWebSocket:
		r.Method = "GET"
		r.BodyType, r.Body, r.Form, r.GraphQL = BodyNone, nil, nil, nil
		r.Checks = nil
	default:
		r.GraphQL, r.WS = nil, nil
	}
	switch r.BodyType {
	case BodyNone:
		r.Body, r.Form = nil, nil
	case BodyFormURLEncoded, BodyMultipart:
		r.Body = nil
	default:
		r.Form = nil
	}
	if r.AuthMode != AuthModeProfile {
		r.AuthProfileID = nil
	}
	if r.HooksScript != nil && strings.TrimSpace(*r.HooksScript) == "" {
		r.HooksScript = nil
	}
	if r.Protocol != ProtocolREST || r.FileScript != nil && strings.TrimSpace(r.FileScript.Source) == "" {
		r.FileScript = nil
	}
	for _, list := range []*[]KV{&r.QueryParams, &r.Headers, &r.Cookies} {
		if *list == nil {
			*list = []KV{}
		}
	}
	if r.Checks == nil {
		r.Checks = []Check{}
	}
}

// Validate checks a normalized request spec.
func (r *RequestSpec) Validate(lim Limits) error {
	var v Validator
	ValidateName(&v, "name", r.Name)

	switch r.Protocol {
	case ProtocolREST:
		v.Check(slices.Contains(Methods, r.Method), "method", "must be one of "+strings.Join(Methods, ", "))
		ValidateTargetURL(&v, "url", r.URL, "https", "http")
	case ProtocolGraphQL:
		ValidateTargetURL(&v, "url", r.URL, "https", "http")
		v.Check(r.Settings.GraphQLMethod == "POST" || r.Settings.GraphQLMethod == "GET", "settings.graphqlMethod", "must be POST or GET")
		if v.Check(r.GraphQL != nil, "graphql", "is required for GraphQL requests") {
			validateGraphQL(&v, r.GraphQL, lim)
		}
	case ProtocolWebSocket:
		ValidateTargetURL(&v, "url", r.URL, "wss", "ws")
		if v.Check(r.WS != nil, "ws", "is required for WebSocket requests") {
			v.Merge("ws", r.WS.validate(lim))
		}
	default:
		v.Addf("protocol", "must be rest, graphql or websocket")
	}

	ValidateKVs(&v, "queryParams", r.QueryParams, KVQuery)
	ValidateKVs(&v, "headers", r.Headers, KVHeader)
	ValidateKVs(&v, "cookies", r.Cookies, KVCookie)
	r.validateBody(&v, lim)
	validateChecks(&v, r.Checks)
	validateSettings(&v, r.Settings)

	switch r.AuthMode {
	case AuthModeInherit, AuthModeNone:
	case AuthModeProfile:
		v.Check(r.AuthProfileID != nil, "authProfileId", "is required when authMode is profile")
	default:
		v.Addf("authMode", "must be inherit, none or profile")
	}
	ValidateScript(&v, "hooksScript", r.HooksScript, lim)
	if f := r.FileScript; f != nil {
		v.Check(f.Language == FileScriptPython || f.Language == FileScriptJavaScript, "fileScript.language", "must be python or javascript")
		ValidateScript(&v, "fileScript.source", &f.Source, lim)
	}
	return v.Err()
}

// ValidateScript checks the size of an optional hooks module.
func ValidateScript(v *Validator, field string, script *string, lim Limits) {
	if script != nil && len(*script) > lim.MaxScriptBytes {
		v.Addf(field, "must be at most %d bytes", lim.MaxScriptBytes)
	}
}

func validateGraphQL(v *Validator, g *GraphQL, lim Limits) {
	v.Check(strings.TrimSpace(g.Query) != "", "graphql.query", "is required")
	v.Check(len(g.Query) <= lim.MaxStoredBodyBytes, "graphql.query", fmt.Sprintf("must be at most %d bytes", lim.MaxStoredBodyBytes))
	v.Check(len(g.Variables) <= lim.MaxStoredBodyBytes, "graphql.variables", fmt.Sprintf("must be at most %d bytes", lim.MaxStoredBodyBytes))
	v.Check(len(g.OperationName) <= MaxNameLen, "graphql.operationName", "is too long")
	// Variables must be a JSON object unless templates make them unparseable before run time.
	if vars := strings.TrimSpace(g.Variables); vars != "" && !HasTemplate(vars) {
		var obj map[string]any
		v.Check(json.Unmarshal([]byte(vars), &obj) == nil, "graphql.variables", "must be a JSON object")
	}
}

func (r *RequestSpec) validateBody(v *Validator, lim Limits) {
	switch r.BodyType {
	case BodyNone:
	case BodyJSON, BodyRaw:
		if r.Body != nil {
			v.Check(len(*r.Body) <= lim.MaxStoredBodyBytes, "body", fmt.Sprintf("must be at most %d bytes", lim.MaxStoredBodyBytes))
		}
	case BodyBinary:
		if r.Body == nil {
			v.Addf("body", "is required for binary bodies (base64)")
			return
		}
		raw, err := base64.StdEncoding.DecodeString(*r.Body)
		if v.Check(err == nil, "body", "must be standard base64 for binary bodies") {
			v.Check(len(raw) <= lim.MaxStoredBodyBytes, "body", fmt.Sprintf("decoded size must be at most %d bytes", lim.MaxStoredBodyBytes))
		}
	case BodyFormURLEncoded, BodyMultipart:
		validateForm(v, r.Form, r.BodyType, lim)
	default:
		v.Addf("bodyType", "must be none, json, raw, form_urlencoded, multipart or binary")
	}
}

func validateForm(v *Validator, fields []FormField, bt BodyType, lim Limits) {
	if len(fields) > MaxKVItems {
		v.Addf("form", "must have at most %d fields", MaxKVItems)
		return
	}
	total := 0
	for i, f := range fields {
		p := fmt.Sprintf("form[%d]", i)
		total += len(f.Key) + len(f.Value) + len(f.ContentBase64)
		switch f.Type {
		case "text", "":
			v.Check(f.ContentBase64 == "" && f.FileName == "", p, "text fields cannot carry file content")
		case "file":
			if !v.Check(bt == BodyMultipart, p+".type", "file fields require a multipart body") {
				continue
			}
			_, err := base64.StdEncoding.DecodeString(f.ContentBase64)
			v.Check(err == nil, p+".contentBase64", "must be standard base64")
			v.Check(f.FileName != "" && len(f.FileName) <= MaxNameLen && !strings.ContainsAny(f.FileName, "\r\n\"/\\"), p+".fileName", "is required and must be a plain file name")
		default:
			v.Addf(p+".type", "must be text or file")
		}
		if f.Enabled {
			v.Check(f.Key != "", p+".key", "is required for enabled fields")
		}
		v.Check(!strings.ContainsAny(f.Key+f.ContentType, "\r\n\x00"), p, "must not contain line breaks or NUL")
	}
	v.Check(total <= lim.MaxStoredBodyBytes, "form", fmt.Sprintf("total size must be at most %d bytes", lim.MaxStoredBodyBytes))
}

func validateChecks(v *Validator, checks []Check) {
	if len(checks) > 50 {
		v.Addf("checks", "must have at most 50 entries")
		return
	}
	for i, c := range checks {
		p := fmt.Sprintf("checks[%d]", i)
		v.Check(len(c.Name) <= MaxNameLen, p+".name", "is too long")
		switch c.Type {
		case CheckStatusIn:
			if v.Check(len(c.Statuses) > 0 && len(c.Statuses) <= 50, p+".statuses", "must list 1 to 50 status codes") {
				for _, s := range c.Statuses {
					if !v.Check(s >= 100 && s <= 599, p+".statuses", "status codes must be between 100 and 599") {
						break
					}
				}
			}
		case CheckStatusRange:
			v.Check(c.Min >= 100 && c.Max <= 599 && c.Min <= c.Max, p, "min and max must satisfy 100 <= min <= max <= 599")
		case CheckResponseTimeLT:
			v.Check(c.MaxMs >= 1 && c.MaxMs <= 600_000, p+".maxMs", "must be between 1 and 600000")
		case CheckBodyContains:
			v.Check(c.Contains != "" && len(c.Contains) <= 4096, p+".contains", "must be 1 to 4096 bytes")
		case CheckJSONPathEquals:
			v.Check(ValidJSONPath(c.Path), p+".path", "must be a JSONPath like $.data.items[0].id")
			v.Check(len(c.Equals) > 0 && json.Valid(c.Equals) && len(c.Equals) <= 4096, p+".equals", "must be a JSON value")
		case CheckGraphQLNoErrors:
		default:
			v.Addf(p+".type", "unknown check type %q", c.Type)
		}
	}
}

func validateSettings(v *Validator, s RequestSettings) {
	v.Check(s.TimeoutMs >= 100 && s.TimeoutMs <= 600_000, "settings.timeoutMs", "must be between 100 and 600000")
	v.Check(s.MaxRedirects >= 0 && s.MaxRedirects <= 20, "settings.maxRedirects", "must be between 0 and 20")
}

var wsPayloadTypes = []string{"text", "json", "binary"}

func validatePayload(v *Validator, field, typ, payload string, lim Limits) {
	if !v.Check(slices.Contains(wsPayloadTypes, typ), field+"Type", "must be text, json or binary") {
		return
	}
	v.Check(len(payload) <= lim.MaxWSPayloadBytes, field, fmt.Sprintf("must be at most %d bytes", lim.MaxWSPayloadBytes))
	if typ == "binary" {
		_, err := base64.StdEncoding.DecodeString(payload)
		v.Check(err == nil, field, "must be standard base64 for binary payloads")
	}
}

func (w *WSConfig) validate(lim Limits) error {
	var v Validator
	if v.Check(len(w.Subprotocols) <= 10, "subprotocols", "must have at most 10 entries") {
		for i, sp := range w.Subprotocols {
			v.Check(sp != "" && headerToken.MatchString(sp), fmt.Sprintf("subprotocols[%d]", i), "is not a valid subprotocol token")
		}
	}
	switch w.SessionMode {
	case "steps":
		v.Check(len(w.Steps) > 0, "steps", "must have at least one step")
		v.Check(w.Hold == nil, "hold", "is only allowed in hold mode")
	case "hold":
		if v.Check(w.Hold != nil, "hold", "is required in hold mode") {
			v.Check(w.Hold.Seconds >= 1 && w.Hold.Seconds <= MaxLoadDurationSec, "hold.seconds", "must be between 1 and 604800")
			v.Check(w.Hold.EveryMs >= 10 && w.Hold.EveryMs <= 3_600_000, "hold.everyMs", "must be between 10 and 3600000")
			validatePayload(&v, "hold.payload", w.Hold.PayloadType, w.Hold.Payload, lim)
		}
	default:
		v.Addf("sessionMode", "must be steps or hold")
	}
	if len(w.Steps) > 100 {
		v.Addf("steps", "must have at most 100 steps")
		return v.Err()
	}
	for i, s := range w.Steps {
		p := fmt.Sprintf("steps[%d]", i)
		switch s.Type {
		case "send":
			validatePayload(&v, p+".payload", s.PayloadType, s.Payload, lim)
		case "expect":
			v.Check(s.TimeoutMs >= 1 && s.TimeoutMs <= 600_000, p+".timeoutMs", "must be between 1 and 600000")
			if !v.Check(s.Match != nil, p+".match", "is required") {
				continue
			}
			switch s.Match.Type {
			case "contains":
				v.Check(s.Match.Value != "" && len(s.Match.Value) <= 4096, p+".match.value", "must be 1 to 4096 bytes")
			case "regex":
				v.Check(s.Match.Value != "" && len(s.Match.Value) <= 1024, p+".match.value", "must be 1 to 1024 bytes")
			case "jsonpath_equals":
				v.Check(ValidJSONPath(s.Match.Path), p+".match.path", "must be a JSONPath like $.type")
				v.Check(len(s.Match.Equals) > 0 && json.Valid(s.Match.Equals), p+".match.equals", "must be a JSON value")
			default:
				v.Addf(p+".match.type", "must be contains, regex or jsonpath_equals")
			}
		case "wait":
			v.Check(s.DurationMs >= 1 && s.DurationMs <= 600_000, p+".durationMs", "must be between 1 and 600000")
		case "ping", "close":
		default:
			v.Addf(p+".type", "must be send, expect, wait, ping or close")
		}
	}
	return v.Err()
}

// EncodeForm serializes form fields for the body column.
func EncodeForm(fields []FormField) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(fields); err != nil {
		return "", err
	}
	return strings.TrimSpace(buf.String()), nil
}
