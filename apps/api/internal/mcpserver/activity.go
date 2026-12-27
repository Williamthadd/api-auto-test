package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
)

// Every tool call is recorded, so that the person can see in the app what the
// AI did: reads, changes, and what was refused. The record is written before the
// tool runs; if that fails, the tool does not run. Texts are masked like
// everything the AI gets, because the AI may have written a credential itself.

// toolActions says what each tool does, and how to name an attempt that failed:
// "Tried to add requests: ...".
var toolActions = map[string]struct {
	action  domain.MCPAction
	attempt string
}{
	"list_requests":      {domain.MCPRead, "list the requests"},
	"get_request":        {domain.MCPRead, "read a request"},
	"list_environments":  {domain.MCPRead, "list the environments"},
	"list_auth_profiles": {domain.MCPRead, "list the auth profiles"},
	"create_collection":  {domain.MCPCreate, "create a collection"},
	"create_requests":    {domain.MCPCreate, "add requests"},
	"update_request":     {domain.MCPUpdate, "change a request"},
	"delete_requests":    {domain.MCPDelete, "delete requests"},

	"list_automation_tests":  {domain.MCPRead, "list the automation tests"},
	"get_automation_test":    {domain.MCPRead, "read an automation test"},
	"create_automation_test": {domain.MCPCreate, "create an automation test"},
	"update_automation_test": {domain.MCPUpdate, "change an automation test"},
}

var toolName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

const (
	maxSummary    = 500   // characters of a summary; the column holds 1000
	maxLoggedText = 4000  // characters of one value or message
	maxLogged     = 200e3 // bytes of all values of one call
	maxClient     = 200   // characters, the size of the column
	finishTimeout = 5 * time.Second
)

// call is one tool call: the workspace it works in and what is recorded of it.
// The tool fills in the record.
type call struct {
	actor    domain.Actor
	actorErr error

	action    domain.MCPAction
	attempt   string
	summary   string // empty until the tool did what it was asked to
	unchanged bool   // it was asked to change something, and changed nothing
	detail    domain.MCPActivityDetail

	started bool // the arguments were valid and the tool ran
	failed  bool // an internal error
}

type callKey struct{}

func callFrom(ctx context.Context) *call {
	c, ok := ctx.Value(callKey{}).(*call)
	if !ok {
		return &call{actorErr: errors.New("tool called without a record")}
	}
	return c
}

// done records what the tool did. A tool calls it as soon as that is certain.
func (c *call) done(items []domain.MCPItem, format string, args ...any) {
	c.summary, c.detail.Items = fmt.Sprintf(format, args...), items
}

// record is middleware that wraps every tool call, also those the SDK refuses
// itself because the tool does not exist or the arguments are wrong.
func (s *server) record(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		r, ok := req.(*mcp.CallToolRequest)
		if !ok || !mcp.HasParams(req) {
			return next(ctx, method, req)
		}
		start := time.Now()
		tool, action, attempt := r.Params.Name, domain.MCPUnknown, ""
		if known, ok := toolActions[tool]; ok {
			action, attempt = known.action, known.attempt
		} else {
			if !toolName.MatchString(tool) || hideText(tool) != tool {
				tool = "unknown"
			}
			attempt = fmt.Sprintf("use %q, which does not exist here", tool)
		}
		c := &call{action: action, attempt: attempt}
		c.actor, c.actorErr = s.resolveActor(ctx, r.Params.Arguments)
		ctx = context.WithValue(ctx, callKey{}, c)
		if c.actorErr != nil {
			// Without a workspace a tool cannot reach anything, so the order does not matter.
			res, err := next(ctx, method, req)
			s.recordEverywhere(ctx, c, tool, attempt, clientName(r), time.Since(start))
			return res, err
		}

		id, err := s.backend.StartMCPActivity(ctx, c.actor, tool, action, "Started to "+attempt, clientName(r))
		if err != nil {
			s.logger.ErrorContext(ctx, "mcp activity not recorded, call refused", "tool", tool, "error", err)
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{
				Text: "Nothing was done, because the app could not write this call to its activity log. The log of the app has the details."}}}, nil
		}
		res, err := next(ctx, method, req)
		o := c.outcome(res, err)
		if s.local != nil {
			s.local.result.ActivityID, s.local.result.Status, s.local.result.Summary = id, o.Status, o.Summary
		}
		o.Duration = time.Since(start)
		// The AI may have hung up; what it did is recorded all the same.
		finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
		defer cancel()
		if err := s.backend.FinishMCPActivity(finish, c.actor, id, o); err != nil {
			s.logger.ErrorContext(ctx, "mcp activity not finished", "tool", tool, "activity_id", id, "error", err)
		}
		return res, err
	}
}

// recordEverywhere records a call that named no workspace, or a wrong one, in
// all workspaces of the caller: the person should not have to know where to look
// for an AI that tried something odd. Other members see these entries, so they
// hold nothing the AI wrote and no name of another workspace.
func (s *server) recordEverywhere(ctx context.Context, c *call, tool, attempt, client string, took time.Duration) {
	o := service.MCPActivityOutcome{Status: domain.MCPRefused, Summary: "Tried to " + attempt, Duration: took}
	switch {
	case !errors.Is(c.actorErr, domain.ErrInvalid) && !errors.Is(c.actorErr, domain.ErrNotFound):
		o.Status = domain.MCPFailed
	case c.action != domain.MCPUnknown:
		reason := "the AI did not name one of your workspaces"
		o.Summary += ": " + reason
		o.Detail = &domain.MCPActivityDetail{Error: reason}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	workspaces, err := s.backend.ListWorkspaces(ctx, s.caller.User)
	for _, w := range workspaces {
		a := domain.Actor{UserID: s.caller.User.ID, WorkspaceID: w.ID, Role: w.Role, IP: s.caller.IP}
		id, startErr := s.backend.StartMCPActivity(ctx, a, tool, c.action, o.Summary, client)
		if startErr == nil {
			startErr = s.backend.FinishMCPActivity(ctx, a, id, o)
		}
		err = errors.Join(err, startErr)
	}
	if err != nil || len(workspaces) == 0 {
		s.logger.WarnContext(ctx, "mcp call without a workspace is not in an activity log", "tool", tool, "user_id", s.caller.User.ID, "error", err)
	}
}

// outcome turns the result of a call into its record.
func (c *call) outcome(res mcp.Result, err error) service.MCPActivityOutcome {
	reason := ""
	switch r, _ := res.(*mcp.CallToolResult); {
	case err == nil && r != nil && !r.IsError:
		o := service.MCPActivityOutcome{Status: domain.MCPDone, Summary: cut(c.summary, maxSummary), Detail: bounded(c.detail)}
		if c.unchanged {
			o.Status = domain.MCPUnchanged
		}
		return o
	case c.started && r != nil:
		reason = errorText(r)
	case r != nil:
		// The message of the schema check can quote what the AI wrote, credentials included.
		reason = "the call did not have the right form, so nothing was done"
	case c.action != domain.MCPUnknown:
		c.failed = true
	}
	o := service.MCPActivityOutcome{Status: domain.MCPRefused, Summary: "Tried to " + c.attempt}
	if c.failed {
		o.Status = domain.MCPFailed
	}
	if c.summary != "" {
		// It failed after its work was done; say both.
		o.Summary = c.summary
	}
	if reason != "" {
		reason = hideMessage(reason)
		o.Summary += ": " + reason
		c.detail.Error = cut(reason, maxLoggedText)
	}
	o.Summary, o.Detail = cut(o.Summary, maxSummary), bounded(c.detail)
	return o
}

func errorText(r *mcp.CallToolResult) string {
	for _, part := range r.Content {
		if t, ok := part.(*mcp.TextContent); ok {
			return t.Text
		}
	}
	return ""
}

// bounded leaves values out when all of them together are too long.
func bounded(d domain.MCPActivityDetail) *domain.MCPActivityDetail {
	size := 0
	for i := range d.Items {
		it := &d.Items[i]
		n := 0
		for _, c := range it.Changes {
			n += len(c.Before) + len(c.After)
		}
		if size += n; size > maxLogged {
			it.Changes, d.Shortened = nil, true
		}
	}
	if len(d.Items) == 0 && len(d.Warnings) == 0 && d.Error == "" {
		return nil
	}
	return &d
}

// hideMessage is hideText for a message in which credentials are already
// replaced by marks: "token=[[hidden]]" alone is no reason to hide all of it.
func hideMessage(s string) string {
	if t := strings.ReplaceAll(s, hiddenMark, "{"); hideText(t) != t {
		return hiddenMark
	}
	return s
}

// clientName is what the AI tool calls itself: "claude-code/2.1.0". Only newer
// clients say it in every call; for others it is the user agent.
func clientName(r *mcp.CallToolRequest) string {
	name := ""
	if info := r.ClientInfo(); info != nil && info.Name != "" {
		name = strings.TrimSuffix(info.Name+"/"+info.Version, "/")
	}
	if extra := r.GetExtra(); name == "" && extra != nil {
		name = extra.Header.Get("User-Agent")
	}
	name = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, ""))
	return cut(hideText(name), maxClient)
}

// cut shortens a text to n characters.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// quoteNames lists names for a summary: "A", "B" and 3 more.
func quoteNames(names []string) string {
	const shown = 3
	var b strings.Builder
	for i, n := range names {
		if i == shown {
			fmt.Fprintf(&b, " and %d more", len(names)-shown)
			break
		}
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(quoteName(n))
	}
	return b.String()
}

func quoteName(n string) string { return `"` + cut(hideText(n), 80) + `"` }

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// --- items and their fields ---------------------------------------------

func item(r domain.Request, outcome domain.MCPItemOutcome) domain.MCPItem {
	return domain.MCPItem{Type: "request", ID: r.ID, Name: hideText(r.Name), Method: r.Method, URL: cut(fullURL(r), maxLoggedText), Outcome: outcome}
}

// field is one part of a request in the activity log.
type field struct {
	name   string // as the person reads it
	shown  func(v requestView, r domain.Request, profiles map[uint64]string) string
	stored func(r domain.Request) any // what decides whether it changed
}

var requestFields = []field{
	{"name", func(_ requestView, r domain.Request, _ map[uint64]string) string { return hideText(r.Name) }, func(r domain.Request) any { return r.Name }},
	{"protocol", func(_ requestView, r domain.Request, _ map[uint64]string) string { return string(r.Protocol) }, func(r domain.Request) any { return r.Protocol }},
	{"method", func(_ requestView, r domain.Request, _ map[uint64]string) string { return r.Method }, func(r domain.Request) any { return r.Method }},
	{"URL", func(v requestView, _ domain.Request, _ map[uint64]string) string { return v.URL }, func(r domain.Request) any { return r.URL }},
	{"params", func(v requestView, _ domain.Request, _ map[uint64]string) string { return pairLines(v.QueryParams) }, func(r domain.Request) any { return r.QueryParams }},
	{"headers", func(v requestView, _ domain.Request, _ map[uint64]string) string { return pairLines(v.Headers) }, func(r domain.Request) any { return r.Headers }},
	{"cookies", func(v requestView, _ domain.Request, _ map[uint64]string) string { return pairLines(v.Cookies) }, func(r domain.Request) any { return r.Cookies }},
	{"body type", func(_ requestView, r domain.Request, _ map[uint64]string) string { return string(r.BodyType) }, func(r domain.Request) any { return r.BodyType }},
	{"body", func(v requestView, r domain.Request, _ map[uint64]string) string {
		if v.Body != nil {
			return *v.Body
		}
		if r.Body != nil {
			return "a file, which is not shown"
		}
		return ""
	}, func(r domain.Request) any { return r.Body }},
	{"form", func(v requestView, _ domain.Request, _ map[uint64]string) string { return formLines(v.Form) }, func(r domain.Request) any { return r.Form }},
	{"GraphQL", func(v requestView, _ domain.Request, _ map[uint64]string) string {
		if v.GraphQL == nil {
			return ""
		}
		out := v.GraphQL.Query
		if v.GraphQL.Variables != "" {
			out += "\n\nVariables: " + v.GraphQL.Variables
		}
		if v.GraphQL.OperationName != "" {
			out += "\n\nOperation: " + v.GraphQL.OperationName
		}
		return out
	}, func(r domain.Request) any { return r.GraphQL }},
	{"WebSocket", func(v requestView, _ domain.Request, _ map[uint64]string) string {
		if v.WebSocket == nil {
			return ""
		}
		return indented(v.WebSocket)
	}, func(r domain.Request) any { return r.WS }},
	{"checks", func(v requestView, _ domain.Request, _ map[uint64]string) string {
		if len(v.Checks) == 0 {
			return ""
		}
		return indented(v.Checks)
	}, func(r domain.Request) any { return r.Checks }},
	{"timeout (ms)", func(_ requestView, r domain.Request, _ map[uint64]string) string {
		return fmt.Sprint(r.Settings.TimeoutMs)
	}, func(r domain.Request) any { return r.Settings.TimeoutMs }},
	{"auth", func(_ requestView, r domain.Request, profiles map[uint64]string) string {
		if r.AuthMode != domain.AuthModeProfile || r.AuthProfileID == nil {
			return string(r.AuthMode)
		}
		if name, ok := profiles[*r.AuthProfileID]; ok {
			return fmt.Sprintf("profile %s (id %d)", quoteName(name), *r.AuthProfileID)
		}
		return fmt.Sprintf("profile with id %d", *r.AuthProfileID)
	}, func(r domain.Request) any { return []any{r.AuthMode, r.AuthProfileID} }},
	{"scripts", func(_ requestView, r domain.Request, _ map[uint64]string) string {
		if r.HooksScript == nil && r.FileScript == nil {
			return ""
		}
		return "a script, which is not shown"
	}, func(r domain.Request) any { return []any{r.HooksScript, r.FileScript} }},
}

func pairLines(ps []pair) string {
	lines := make([]string, len(ps))
	for i, p := range ps {
		lines[i] = p.Key + ": " + p.Value + offMark(p.Enabled)
	}
	return strings.Join(lines, "\n")
}

func formLines(fs []formField) string {
	lines := make([]string, len(fs))
	for i, f := range fs {
		value := f.Value
		if f.Type == "file" {
			value = strings.TrimSpace("file " + f.FileName)
		}
		lines[i] = f.Key + ": " + value + offMark(f.Enabled)
	}
	return strings.Join(lines, "\n")
}

func offMark(on *bool) string {
	if enabled(on) {
		return ""
	}
	return " (off)"
}

func indented(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if enc.Encode(v) != nil {
		return ""
	}
	return strings.TrimSpace(b.String())
}

// changes compares two states of a request. Whether a field changed is decided
// by what is stored, so a new password shows as a change without being shown.
func changes(before, after domain.Request, profiles map[uint64]string) []domain.MCPChange {
	old, now := view(before), view(after)
	var out []domain.MCPChange
	for _, f := range requestFields {
		if same(f.stored(before), f.stored(after)) {
			continue
		}
		a, b := f.shown(old, before, profiles), f.shown(now, after, profiles)
		c := domain.MCPChange{Field: f.name, Before: cut(a, maxLoggedText), After: cut(b, maxLoggedText)}
		c.Hidden = c.Before == c.After
		out = append(out, c)
	}
	return out
}

func same(a, b any) bool {
	text := func(v any) string {
		switch j, _ := json.Marshal(v); string(j) {
		case "null", "[]", `""`:
			return ""
		default:
			return string(j)
		}
	}
	return text(a) == text(b)
}

// content lists the fields of a request that was added or deleted, without what
// its item already has and without the defaults.
func content(r domain.Request, profiles map[uint64]string, put func(c *domain.MCPChange, text string)) []domain.MCPChange {
	blank := domain.Request{RequestSpec: domain.RequestSpec{Name: r.Name, Method: r.Method, URL: r.URL,
		Protocol: domain.ProtocolREST, BodyType: domain.BodyNone, AuthMode: domain.AuthModeInherit, Settings: domain.DefaultRequestSettings()}}
	out := changes(blank, r, profiles)
	for i := range out {
		text := out[i].After
		out[i] = domain.MCPChange{Field: out[i].Field}
		put(&out[i], text)
	}
	return out
}

func added(r domain.Request, profiles map[uint64]string) []domain.MCPChange {
	return content(r, profiles, func(c *domain.MCPChange, text string) { c.After = text })
}

func deleted(r domain.Request, profiles map[uint64]string) []domain.MCPChange {
	return content(r, profiles, func(c *domain.MCPChange, text string) { c.Before = text })
}

// profileNames returns the names of the auth profiles that the requests use.
// They only make the log easier to read, so an error is not worth more.
func (s *server) profileNames(ctx context.Context, a domain.Actor, requests ...domain.Request) map[uint64]string {
	used := false
	for _, r := range requests {
		used = used || r.AuthProfileID != nil
	}
	if !used {
		return nil
	}
	profiles, err := s.backend.ListAuthProfiles(ctx, a)
	if err != nil {
		s.logger.WarnContext(ctx, "auth profile names for the mcp activity", "error", err)
		return nil
	}
	out := make(map[uint64]string, len(profiles))
	for _, p := range profiles {
		out[p.ID] = p.Name
	}
	return out
}

func fieldNames(cs []domain.MCPChange) string {
	names := make([]string, len(cs))
	for i, c := range cs {
		names[i] = c.Field
	}
	return strings.Join(names, ", ")
}
