// Package mcpserver offers the saved requests of a workspace to AI tools over
// the Model Context Protocol, so that Claude Code in another project can add and
// change requests here.
//
// Two rules shape it. First, it cannot send anything: Backend, the only way it
// has to the rest of the app, contains no method that sends a request or starts
// a run. Second, it shows no credentials: auth profiles are a name and a type,
// and credentials inside requests and variables are replaced by a mark.
//
// Every tool call is written to the activity log of the workspace (activity.go).
package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
	"github.com/williamthadd/api-auto-test/apps/api/internal/version"
)

// Backend is what the server may do. Never add a method that sends a request,
// starts a run or decrypts a secret; TestMCPCannotSend checks the list.
type Backend interface {
	ListWorkspaces(ctx context.Context, user domain.User) ([]domain.Workspace, error)
	ResolveActor(ctx context.Context, user domain.User, workspaceID uint64, ip string) (domain.Actor, error)
	Tree(ctx context.Context, a domain.Actor) (domain.CollectionTree, error)
	ListRequests(ctx context.Context, a domain.Actor) ([]domain.Request, error)
	GetRequest(ctx context.Context, a domain.Actor, id uint64) (domain.Request, error)
	ListEnvironments(ctx context.Context, a domain.Actor) ([]domain.Environment, error)
	ListAuthProfiles(ctx context.Context, a domain.Actor) ([]domain.AuthProfile, error)
	EnsureCollection(ctx context.Context, a domain.Actor, parentID *uint64, name string) (domain.Collection, bool, error)
	AddRequests(ctx context.Context, a domain.Actor, collectionID uint64, items []service.NewRequest, preview bool) ([]service.AddedRequest, error)
	EditRequest(ctx context.Context, a domain.Actor, id uint64, variantOf *uint64, edit func(*domain.RequestSpec) error) (before, after domain.Request, err error)
	RemoveRequests(ctx context.Context, a domain.Actor, items []service.RequestToRemove, preview bool) ([]domain.Request, error)
	ListFlows(ctx context.Context, a domain.Actor) ([]domain.Flow, error)
	GetFlow(ctx context.Context, a domain.Actor, id uint64) (domain.Flow, error)
	AddFlow(ctx context.Context, a domain.Actor, f domain.FlowSpec) (domain.Flow, error)
	EditFlow(ctx context.Context, a domain.Actor, id uint64, edit func(*domain.FlowSpec) error) (before, after domain.Flow, err error)
	StartMCPActivity(ctx context.Context, a domain.Actor, tool string, action domain.MCPAction, summary, client string) (uint64, error)
	FinishMCPActivity(ctx context.Context, a domain.Actor, id uint64, o service.MCPActivityOutcome) error
}

// Caller is the person whose AI tool is connected.
type Caller struct {
	User domain.User
	IP   string
}

type callerKey struct{}

// WithCaller attaches the authenticated caller to a request's context. Handler
// refuses requests without one.
func WithCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

const instructions = `Bichon Test stores API requests in collections (folders), and automation tests that send saved requests one after the other. Use these tools to add, change and delete saved requests, and to create and change automation tests. Every change is saved at once.

- These tools cannot send requests or run tests, on purpose: saved requests may point at production systems. Do not send them another way either, such as calling this app's HTTP API or the saved URL with curl. The person sends them in the app.
- Call list_requests first. A request that already exists is never added again: change it with update_request.
- Write hosts and values that change as variables, {{baseUrl}}/orders/{{orderId}}. list_environments shows which exist. The person creates missing ones in the app.
- Never write a password, token or key into a request. Use an auth profile (list_auth_profiles) or a variable such as {{token}}.
- [[hidden]] stands for a credential that is stored but not shown. It stays as it is when you leave the field out of an update.
- An automation test is a list of steps; each one sends a saved request, so create missing requests first. What a step checks is saved in its request (checks). A step takes values from earlier responses with inputs. You cannot see responses: ask the person for an example, or tell them which paths you guessed.
- Before deleting, make sure that the person asked for exactly these requests to be deleted.
- The app keeps a log of every call for the person.`

const maxItems = 100

// server holds what the tools of one connection need.
type server struct {
	backend Backend
	logger  *slog.Logger
	caller  Caller
	local   *localCall // only for a call of the app's own chat
}

// Handler serves MCP over HTTP (POST, "streamable HTTP" without sessions).
func Handler(b Backend, logger *slog.Logger, maxBodyBytes int64) http.Handler {
	schemas := mcp.NewSchemaCache()
	return mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		caller, ok := r.Context().Value(callerKey{}).(Caller)
		if !ok {
			return nil // the handler answers 400
		}
		return newServer(&server{backend: b, logger: logger, caller: caller}, schemas)
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: maxBodyBytes})
}

func newServer(s *server, schemas *mcp.SchemaCache) *mcp.Server {
	m := mcp.NewServer(&mcp.Implementation{Name: "bichon-test", Title: "Bichon Test", Version: version.Get().Version},
		&mcp.ServerOptions{Instructions: instructions, Capabilities: &mcp.ServerCapabilities{}, SchemaCache: schemas})
	m.AddReceivingMiddleware(s.record)
	no, yes := false, true
	read := func(title string) *mcp.ToolAnnotations {
		return &mcp.ToolAnnotations{Title: title, ReadOnlyHint: true, IdempotentHint: true, DestructiveHint: &no, OpenWorldHint: &no}
	}
	add := func(title string) *mcp.ToolAnnotations {
		return &mcp.ToolAnnotations{Title: title, IdempotentHint: true, DestructiveHint: &no, OpenWorldHint: &no}
	}
	overwrite := func(title string) *mcp.ToolAnnotations {
		return &mcp.ToolAnnotations{Title: title, IdempotentHint: true, DestructiveHint: &yes, OpenWorldHint: &no}
	}

	tool(m, s, &mcp.Tool{Name: "list_requests", Annotations: read("List requests"),
		Description: "Lists the collections and the saved requests in them: id, name, method and URL. Call this before adding requests."}, s.listRequests)
	tool(m, s, &mcp.Tool{Name: "get_request", Annotations: read("Show a request"),
		Description: "Shows one saved request with its parameters, headers, body, checks and auth mode. Credentials are shown as " + hiddenMark + "."}, s.getRequest)
	tool(m, s, &mcp.Tool{Name: "list_environments", Annotations: read("List environments"),
		Description: "Lists the environments and their variables, which requests use as {{name}}. Secret values are not shown."}, s.listEnvironments)
	tool(m, s, &mcp.Tool{Name: "list_auth_profiles", Annotations: read("List auth profiles"),
		Description: "Lists the auth profiles a request can use: id, name and type. Their settings, user names and passwords are never shown."}, s.listAuthProfiles)
	tool(m, s, &mcp.Tool{Name: "create_collection", Annotations: add("Create a collection"),
		Description: "Creates a collection (folder) for requests. If one with this name exists at the same place, that one is returned."}, s.createCollection)
	tool(m, s, &mcp.Tool{Name: "create_requests", Annotations: add("Add requests"),
		Description: "Saves new requests in a collection. A request whose method and address already exist in the workspace is not added again; the result names the existing one. If one of the requests is invalid, none is saved."}, s.createRequests)
	tool(m, s, &mcp.Tool{Name: "update_request", Annotations: overwrite("Change a request"),
		Description: "Changes a saved request. Only the fields you give are changed; a list you give replaces the whole list."}, s.updateRequest)
	tool(m, s, &mcp.Tool{Name: "delete_requests", Annotations: overwrite("Delete requests"),
		Description: "Deletes saved requests for good, all or none. Give the id and the name of each. Requests used by an automation test are not deleted."}, s.deleteRequests)
	tool(m, s, &mcp.Tool{Name: "list_automation_tests", Annotations: read("List automation tests"),
		Description: "Lists the automation tests: id, name and number of steps."}, s.listTests)
	tool(m, s, &mcp.Tool{Name: "get_automation_test", Annotations: read("Show an automation test"),
		Description: "Shows the steps of one automation test in the order they run, with the values they take from earlier responses."}, s.getTest)
	tool(m, s, &mcp.Tool{Name: "create_automation_test", Annotations: add("Create an automation test"),
		Description: "Saves a new automation test: saved requests that are sent one after the other, when the person runs the test in the app. Its name must be new."}, s.createTest)
	tool(m, s, &mcp.Tool{Name: "update_automation_test", Annotations: overwrite("Change an automation test"),
		Description: "Changes the name or the steps of an automation test. Read it first: the steps you give replace the whole list."}, s.updateTest)
	return m
}

// tool registers a tool whose result is plain JSON text.
func tool[In any](m *mcp.Server, s *server, t *mcp.Tool, run func(context.Context, In) (any, error)) {
	if _, ok := toolActions[t.Name]; !ok {
		panic("mcp tool without an entry in toolActions: " + t.Name) // would be recorded as a tool that does not exist
	}
	mcp.AddTool(m, t, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		callFrom(ctx).started = true
		out, err := run(ctx, in)
		if err != nil {
			return nil, nil, s.explain(ctx, t.Name, err)
		}
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false) // "&" in a URL must stay readable
		if err := enc.Encode(out); err != nil {
			return nil, nil, s.explain(ctx, t.Name, err)
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.TrimSpace(b.String())}}}, nil, nil
	})
}

// explain turns an error into the message the AI gets. Unexpected errors are
// logged and stay internal.
func (s *server) explain(ctx context.Context, toolName string, err error) error {
	var dup *service.DuplicateRequestError
	switch {
	case errors.As(err, &dup):
		return errors.New(duplicateReason(dup))
	case errors.Is(err, domain.ErrInvalid), errors.Is(err, domain.ErrNotFound), errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrForbidden):
		return err
	}
	callFrom(ctx).failed = true
	s.logger.ErrorContext(ctx, "mcp tool failed", "tool", toolName, "error", err)
	return errors.New("the app could not do this because of an internal error; its log has the details")
}

func duplicateReason(d *service.DuplicateRequestError) string {
	where := fmt.Sprintf("request %d %q (%s %s)", d.Existing.ID, d.Existing.Name, d.Existing.Method, fullURL(d.Existing))
	if d.Existing.ID == 0 {
		where = fmt.Sprintf("%q in the same call (%s %s)", d.Existing.Name, d.Existing.Method, fullURL(d.Existing))
	}
	if d.Identical {
		return "This request already exists: " + where + "."
	}
	return "A request with this method and address already exists: " + where +
		". Change that one with update_request. Only if the person wants a second one with other parameters, body or auth, pass its id as variantOf."
}

// --- workspace ----------------------------------------------------------

type workspaceArg struct {
	WorkspaceID *uint64 `json:"workspaceId,omitempty" jsonschema:"only needed if there are several workspaces"`
}

// resolveActor finds the workspace of a call before its tool runs, from the raw
// arguments: a call that is refused for other arguments is recorded there too.
func (s *server) resolveActor(ctx context.Context, arguments json.RawMessage) (domain.Actor, error) {
	if s.local != nil {
		return s.backend.ResolveActor(ctx, s.caller.User, s.local.workspaceID, s.caller.IP)
	}
	var in workspaceArg
	_ = json.Unmarshal(arguments, &in) // the schema check reports what is wrong
	id := in.WorkspaceID
	if id == nil {
		all, err := s.backend.ListWorkspaces(ctx, s.caller.User)
		if err != nil {
			return domain.Actor{}, err
		}
		if len(all) != 1 {
			names := make([]string, len(all))
			for i, w := range all {
				names[i] = fmt.Sprintf("%d %q", w.ID, w.Name)
			}
			return domain.Actor{}, domain.Invalid("workspaceId", "is required, because there are %d workspaces: %s", len(all), strings.Join(names, ", "))
		}
		id = &all[0].ID
	}
	return s.backend.ResolveActor(ctx, s.caller.User, *id, s.caller.IP)
}

// workspace is where the call works and is recorded. Tools take it from here
// and not from their input, so the two cannot differ.
func (c *call) workspace() (domain.Actor, error) { return c.actor, c.actorErr }

// --- reading ------------------------------------------------------------

type listRequestsInput struct {
	workspaceArg
	CollectionID *uint64 `json:"collectionId,omitempty" jsonschema:"only the requests in this collection"`
}

type collectionRow struct {
	ID            uint64  `json:"id"`
	Path          string  `json:"path"`
	AuthProfileID *uint64 `json:"authProfileId,omitempty"`
}

type requestRow struct {
	ID           uint64 `json:"id"`
	CollectionID uint64 `json:"collectionId"`
	Name         string `json:"name"`
	Protocol     string `json:"protocol,omitempty"` // only if it is not rest
	Method       string `json:"method"`
	URL          string `json:"url"`
}

func row(r domain.Request) requestRow {
	out := requestRow{ID: r.ID, CollectionID: r.CollectionID, Name: r.Name, Method: r.Method, URL: fullURL(r)}
	if r.Protocol != domain.ProtocolREST {
		out.Protocol = string(r.Protocol)
	}
	return out
}

// fullURL is the URL with the enabled parameters, without credentials.
func fullURL(r domain.Request) string {
	out := hideURL(r.URL)
	for _, p := range r.QueryParams {
		if !p.Enabled {
			continue
		}
		sep := "?"
		if strings.Contains(out, "?") {
			sep = "&"
		}
		out += sep + p.Key + "=" + hideValue(p.Key, p.Value)
	}
	return out
}

// origin is the part of a URL that decides who receives the request.
func origin(url string) string {
	url = hideURL(url)
	start := 0
	if i := strings.Index(url, "://"); i >= 0 {
		start = i + 3
	}
	if end := strings.IndexAny(url[start:], "/?#"); end >= 0 {
		return url[:start+end]
	}
	return url
}

func (s *server) listRequests(ctx context.Context, in listRequestsInput) (any, error) {
	c := callFrom(ctx)
	a, err := c.workspace()
	if err != nil {
		return nil, err
	}
	tree, err := s.backend.Tree(ctx, a)
	if err != nil {
		return nil, err
	}
	requests, err := s.backend.ListRequests(ctx, a)
	if err != nil {
		return nil, err
	}
	byID := map[uint64]domain.Collection{}
	for _, c := range tree.Collections {
		byID[c.ID] = c
	}
	out := struct {
		Collections []collectionRow `json:"collections"`
		Requests    []requestRow    `json:"requests"`
	}{[]collectionRow{}, []requestRow{}}
	for _, c := range tree.Collections {
		path := c.Name
		for p, depth := c.ParentID, 0; p != nil && depth < domain.MaxCollectionDepth; depth++ {
			path = byID[*p].Name + " / " + path
			p = byID[*p].ParentID
		}
		out.Collections = append(out.Collections, collectionRow{ID: c.ID, Path: path, AuthProfileID: c.AuthProfileID})
	}
	for _, r := range requests {
		if in.CollectionID == nil || *in.CollectionID == r.CollectionID {
			out.Requests = append(out.Requests, row(r))
		}
	}
	c.done(nil, "Listed %s in %s", plural(len(out.Requests), "request"), plural(len(out.Collections), "collection"))
	return out, nil
}

type getRequestInput struct {
	workspaceArg
	ID uint64 `json:"id"`
}

func (s *server) getRequest(ctx context.Context, in getRequestInput) (any, error) {
	c := callFrom(ctx)
	c.attempt = fmt.Sprintf("read request %d", in.ID)
	a, err := c.workspace()
	if err != nil {
		return nil, err
	}
	r, err := s.backend.GetRequest(ctx, a, in.ID)
	if err != nil {
		return nil, err
	}
	c.done([]domain.MCPItem{item(r, domain.MCPItemRead)}, "Read the request %s", quoteName(r.Name))
	return view(r), nil
}

func (s *server) listEnvironments(ctx context.Context, in workspaceArg) (any, error) {
	c := callFrom(ctx)
	a, err := c.workspace()
	if err != nil {
		return nil, err
	}
	envs, err := s.backend.ListEnvironments(ctx, a)
	if err != nil {
		return nil, err
	}
	type variable struct {
		Name   string `json:"name"`
		Value  string `json:"value,omitempty"`
		Secret bool   `json:"secret,omitempty"`
	}
	type environment struct {
		ID        uint64     `json:"id"`
		Name      string     `json:"name"`
		Variables []variable `json:"variables"`
	}
	out := make([]environment, len(envs))
	for i, e := range envs {
		out[i] = environment{ID: e.ID, Name: e.Name, Variables: []variable{}}
		for _, v := range e.Variables {
			shown := variable{Name: v.Key, Secret: v.IsSecret}
			if !v.IsSecret && v.Value != nil {
				if shown.Value = hideValue(v.Key, *v.Value); shown.Value != hiddenMark {
					shown.Value = hideURL(shown.Value)
				}
			}
			out[i].Variables = append(out[i].Variables, shown)
		}
	}
	c.done(nil, "Listed the variables of %s", plural(len(out), "environment"))
	return map[string]any{"environments": out}, nil
}

func (s *server) listAuthProfiles(ctx context.Context, in workspaceArg) (any, error) {
	c := callFrom(ctx)
	a, err := c.workspace()
	if err != nil {
		return nil, err
	}
	profiles, err := s.backend.ListAuthProfiles(ctx, a)
	if err != nil {
		return nil, err
	}
	// Only these three: the settings hold user names and addresses, and a login
	// request in them can hold a password that somebody typed into its body.
	type profile struct {
		ID   uint64 `json:"id"`
		Name string `json:"name"`
		Type string `json:"type"`
	}
	out := make([]profile, len(profiles))
	for i, p := range profiles {
		out[i] = profile{ID: p.ID, Name: hideText(p.Name), Type: string(p.Type)}
	}
	c.done(nil, "Listed %s: names and types only", plural(len(out), "auth profile"))
	return map[string]any{"authProfiles": out}, nil
}

// --- writing ------------------------------------------------------------

type createCollectionInput struct {
	workspaceArg
	Name     string  `json:"name"`
	ParentID *uint64 `json:"parentId,omitempty" jsonschema:"the collection to create it in; left out: at the top"`
}

func (s *server) createCollection(ctx context.Context, in createCollectionInput) (any, error) {
	c := callFrom(ctx)
	c.attempt = "create the collection " + quoteName(in.Name)
	a, err := c.workspace()
	if err != nil {
		return nil, err
	}
	col, created, err := s.backend.EnsureCollection(ctx, a, in.ParentID, in.Name)
	if err != nil {
		return nil, err
	}
	it := domain.MCPItem{Type: "collection", ID: col.ID, Name: hideText(col.Name), Outcome: domain.MCPItemCreated}
	if created {
		c.done([]domain.MCPItem{it}, "Created the collection %s", quoteName(col.Name))
	} else {
		c.unchanged, it.Outcome = true, domain.MCPItemSkipped
		c.done([]domain.MCPItem{it}, "The collection %s exists already", quoteName(col.Name))
	}
	return map[string]any{"id": col.ID, "name": col.Name, "created": created}, nil
}

type newRequest struct {
	Name string `json:"name" jsonschema:"short and clear, such as List orders"`
	URL  string `json:"url" jsonschema:"absolute, or starting with a variable: {{baseUrl}}/orders/{{orderId}}"`
	optionalFields
	VariantOf *uint64 `json:"variantOf,omitempty" jsonschema:"the id of the existing request with the same method and address, if the person wants a second one"`
}

type createRequestsInput struct {
	workspaceArg
	CollectionID uint64       `json:"collectionId"`
	Requests     []newRequest `json:"requests" jsonschema:"1 to 100 requests"`
	Preview      bool         `json:"preview,omitempty" jsonschema:"true: save nothing, only say what would be added and what already exists"`
}

func checkCount(field string, n int) error {
	if n < 1 || n > maxItems {
		return domain.Invalid(field, "must have 1 to %d entries", maxItems)
	}
	return nil
}

func (s *server) createRequests(ctx context.Context, in createRequestsInput) (any, error) {
	c := callFrom(ctx)
	names := make([]string, len(in.Requests))
	for i, r := range in.Requests {
		names[i] = r.Name
	}
	c.attempt = "add " + quoteNames(names)
	if err := checkCount("requests", len(in.Requests)); err != nil {
		c.attempt = "add " + plural(len(in.Requests), "request")
		return nil, err
	}
	a, err := c.workspace()
	if err != nil {
		return nil, err
	}
	items := make([]service.NewRequest, len(in.Requests))
	var v domain.Validator
	for i, r := range in.Requests {
		spec := domain.RequestSpec{Name: r.Name, URL: r.URL, Settings: domain.DefaultRequestSettings()}
		field := fmt.Sprintf("requests[%d]", i)
		if strings.Contains(r.URL, hiddenMark) {
			v.Merge(field, hiddenError("url"))
		}
		v.Merge(field, r.apply(&spec))
		items[i] = service.NewRequest{Spec: spec, VariantOf: r.VariantOf}
	}
	if err := v.Err(); err != nil {
		return nil, err
	}
	results, err := s.backend.AddRequests(ctx, a, in.CollectionID, items, in.Preview)
	if err != nil {
		return nil, err
	}

	type skipped struct {
		Name   string `json:"name"`
		Reason string `json:"reason"`
	}
	out := struct {
		Preview  bool         `json:"preview,omitempty"`
		Added    []requestRow `json:"added"`
		Skipped  []skipped    `json:"skipped"`
		Warnings []string     `json:"warnings,omitempty"`
	}{in.Preview, []requestRow{}, []skipped{}, nil}
	var stored []domain.Request
	for _, r := range results {
		if r.Duplicate != nil {
			out.Skipped = append(out.Skipped, skipped{Name: r.Request.Name, Reason: duplicateReason(r.Duplicate)})
			continue
		}
		stored = append(stored, r.Request)
		out.Added = append(out.Added, row(r.Request))
	}
	s.recordAdded(ctx, c, in, results, stored)
	out.Warnings = s.warnings(ctx, c, stored)
	return out, nil
}

// recordAdded records what create_requests did.
func (s *server) recordAdded(ctx context.Context, c *call, in createRequestsInput, results []service.AddedRequest, stored []domain.Request) {
	profiles := s.profileNames(ctx, c.actor, stored...)
	items := make([]domain.MCPItem, len(results))
	names := make([]string, len(stored))
	for i, r := range stored {
		names[i] = r.Name
	}
	for i, r := range results {
		switch items[i] = item(r.Request, domain.MCPItemCreated); {
		case r.Duplicate != nil:
			items[i].Outcome, items[i].Reason = domain.MCPItemSkipped, hideMessage(duplicateReason(r.Duplicate))
			items[i].ID = r.Duplicate.Existing.ID
			continue
		case in.Preview:
			items[i].Outcome = domain.MCPItemWouldBeNew
		}
		items[i].Changes = added(r.Request, profiles)
	}
	c.unchanged = in.Preview || len(stored) == 0
	skipped := len(results) - len(stored)
	switch {
	case len(stored) == 0:
		c.done(items, "Added nothing: %s already", existing(skipped))
	case in.Preview:
		c.done(items, "Preview, nothing saved: would add %s", quoteNames(names))
	default:
		c.done(items, "Added %s", quoteNames(names))
		if where := s.collectionName(ctx, c.actor, in.CollectionID); where != "" {
			c.summary += " to " + where
		}
	}
	if skipped > 0 && len(stored) > 0 {
		c.summary += fmt.Sprintf("; skipped %s already", existing(skipped))
	}
}

// existing is "1 request that exists" or "2 requests that exist".
func existing(n int) string {
	if n == 1 {
		return "1 request that exists"
	}
	return fmt.Sprintf("%d requests that exist", n)
}

// collectionName is only for the log, so an error does not count.
func (s *server) collectionName(ctx context.Context, a domain.Actor, id uint64) string {
	tree, err := s.backend.Tree(ctx, a)
	if err != nil {
		s.logger.WarnContext(ctx, "collection name for the mcp activity", "error", err)
		return ""
	}
	for _, col := range tree.Collections {
		if col.ID == id {
			return quoteName(col.Name)
		}
	}
	return ""
}

type updateRequestInput struct {
	workspaceArg
	ID   uint64  `json:"id"`
	Name *string `json:"name,omitempty"`
	URL  *string `json:"url,omitempty"`
	optionalFields
	VariantOf *uint64 `json:"variantOf,omitempty" jsonschema:"the id of another request with the same new method and address, if the person wants both"`
}

func (s *server) updateRequest(ctx context.Context, in updateRequestInput) (any, error) {
	c := callFrom(ctx)
	c.attempt = fmt.Sprintf("change request %d", in.ID)
	a, err := c.workspace()
	if err != nil {
		return nil, err
	}
	before, r, err := s.backend.EditRequest(ctx, a, in.ID, in.VariantOf, func(spec *domain.RequestSpec) error {
		c.attempt = fmt.Sprintf("change the request %s", quoteName(spec.Name))
		if in.Name != nil {
			spec.Name = *in.Name
		}
		if in.URL != nil {
			url, ok := restoreURL(*in.URL, spec.URL)
			if !ok {
				return hiddenError("url")
			}
			spec.URL = url
		}
		return in.apply(spec)
	})
	if err != nil {
		return nil, err
	}
	it := item(r, domain.MCPItemUpdated)
	it.Changes = changes(before, r, s.profileNames(ctx, a, before, r))
	if c.unchanged = len(it.Changes) == 0; c.unchanged {
		c.done([]domain.MCPItem{it}, "Saved the request %s as it was", quoteName(r.Name))
	} else {
		c.done([]domain.MCPItem{it}, "Changed the request %s: %s", quoteName(before.Name), fieldNames(it.Changes))
	}
	var warnings []string
	if was, is := origin(before.URL), origin(r.URL); was != is {
		w := fmt.Sprintf("%q now goes to %s instead of %s. If it uses a login, that is sent there too.", hideText(r.Name), is, was)
		c.detail.Warnings = append(c.detail.Warnings, w)
		warnings = append(warnings, w)
	}
	return struct {
		Saved    requestView `json:"saved"`
		Warnings []string    `json:"warnings,omitempty"`
	}{view(r), append(warnings, s.warnings(ctx, c, []domain.Request{r})...)}, nil
}

type deleteRequestsInput struct {
	workspaceArg
	Requests []struct {
		ID   uint64 `json:"id"`
		Name string `json:"name" jsonschema:"the exact name, to make sure that it is the right one"`
	} `json:"requests" jsonschema:"1 to 100 requests"`
}

func (s *server) deleteRequests(ctx context.Context, in deleteRequestsInput) (any, error) {
	c := callFrom(ctx)
	items, names := make([]service.RequestToRemove, len(in.Requests)), make([]string, len(in.Requests))
	for i, r := range in.Requests {
		items[i], names[i] = service.RequestToRemove{ID: r.ID, Name: r.Name}, r.Name
	}
	c.attempt = "delete " + quoteNames(names)
	if err := checkCount("requests", len(in.Requests)); err != nil {
		c.attempt = "delete " + plural(len(in.Requests), "request")
		return nil, err
	}
	a, err := c.workspace()
	if err != nil {
		return nil, err
	}
	if s.local != nil && s.local.approval == Declined {
		return nil, errDeclined
	}
	ask := s.local != nil && s.local.approval != Approved
	removed, err := s.backend.RemoveRequests(ctx, a, items, ask)
	if err != nil {
		return nil, err
	}
	if ask {
		return s.local.ask(c, removed), nil
	}
	profiles := s.profileNames(ctx, a, removed...)
	gone := make([]domain.MCPItem, len(removed))
	for i, r := range removed {
		gone[i] = item(r, domain.MCPItemDeleted)
		gone[i].Changes = deleted(r, profiles)
	}
	c.done(gone, "Deleted %s", quoteNames(names))
	return map[string]any{"deleted": in.Requests}, nil
}

// warnings names the two things the person has to look at: credentials written
// into requests and variables that no environment has. The requests are saved
// by now, so an error here must not look as if they were not.
func (s *server) warnings(ctx context.Context, c *call, requests []domain.Request) []string {
	if len(requests) == 0 {
		return nil
	}
	envs, err := s.backend.ListEnvironments(ctx, c.actor)
	if err != nil {
		s.logger.ErrorContext(ctx, "environments for the mcp warnings", "error", err)
		return []string{"The app could not check which variables are missing."}
	}
	known := map[string]bool{}
	for _, e := range envs {
		for _, v := range e.Variables {
			known[v.Key] = true
		}
	}
	var out, missing []string
	for _, r := range requests {
		if c := view(r).Credentials; len(c) > 0 {
			out = append(out, fmt.Sprintf("%q holds a credential as plain text in: %s. Use an auth profile or a variable instead.", r.Name, strings.Join(c, ", ")))
		}
		text, _ := json.Marshal(r.RequestSpec) // it was just saved as JSON
		for _, t := range template.FindAllString(string(text), -1) {
			name := strings.TrimSpace(strings.Trim(t, "{}"))
			if domain.IdentifierRe.MatchString(name) && !known[name] && !slices.Contains(missing, name) {
				missing = append(missing, name)
			}
		}
	}
	if len(missing) > 0 {
		out = append(out, "No environment has these variables yet, the person has to add them in the app: "+strings.Join(missing, ", ")+".")
	}
	for _, w := range out {
		c.detail.Warnings = append(c.detail.Warnings, hideMessage(w))
	}
	return out
}
