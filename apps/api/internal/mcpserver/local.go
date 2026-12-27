package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// Local lets the app's own AI chat use the tools without the network. They are
// the same tools with the same checks, hiding of credentials and activity log.
// Two things differ: a chat works in one workspace, and nothing is deleted
// before the person has confirmed it.
type Local struct {
	backend Backend
	logger  *slog.Logger
	schemas *mcp.SchemaCache
}

// NewLocal returns the tools for the app's own chat.
func NewLocal(b Backend, logger *slog.Logger) *Local {
	return &Local{backend: b, logger: logger, schemas: mcp.NewSchemaCache()}
}

// Approval is what the person said about a call that deletes something.
type Approval int

// A call that deletes and is not approved does nothing but ask.
const (
	NotAsked Approval = iota
	Approved
	Declined
)

var errDeclined = domain.Conflict("the person was asked and said no, so nothing was deleted. Do not try it again unless they ask for it")

// LocalCall is a call of a tool by the app's own chat.
type LocalCall struct {
	Caller      Caller
	WorkspaceID uint64
	Model       string // for the activity log
	Tool        string
	Args        json.RawMessage
	Approval    Approval
}

// LocalResult is what a call did.
type LocalResult struct {
	Text       string // for the AI
	IsError    bool
	Ask        []domain.AIConfirmItem // not empty: nothing was deleted yet, the person has to confirm this
	ActivityID uint64                 // 0 if the call is not in the activity log
	Status     domain.MCPStatus
	Summary    string
}

type localCall struct {
	workspaceID uint64
	approval    Approval
	result      LocalResult
}

// ask makes a delete wait for the person. It is recorded as a call that changed nothing.
func (l *localCall) ask(c *call, requests []domain.Request) any {
	items := make([]domain.MCPItem, len(requests))
	names := make([]string, len(requests))
	for i, r := range requests {
		items[i], names[i] = item(r, domain.MCPItemRead), r.Name
		l.result.Ask = append(l.result.Ask, domain.AIConfirmItem{ID: r.ID, Name: hideText(r.Name), Method: r.Method, URL: cut(fullURL(r), maxLoggedText)})
	}
	c.unchanged = true
	c.done(items, "Asked you to confirm before deleting %s", quoteNames(names))
	return "The person is asked to confirm this. Nothing is deleted yet."
}

// ChatClient is the name of the app's own chat in the activity log.
const ChatClient = "Bichon chat"

// connect starts a server for one call or list and connects to it in memory.
func (l *Local) connect(ctx context.Context, s *server, model string) (*mcp.ClientSession, func(), error) {
	here, there := mcp.NewInMemoryTransports()
	running, err := newServer(s, l.schemas).Connect(ctx, there, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("start local mcp server: %w", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: ChatClient, Version: model}, nil)
	session, err := client.Connect(ctx, here, nil)
	if err != nil {
		_ = running.Close()
		return nil, nil, fmt.Errorf("connect to the local mcp server: %w", err)
	}
	return session, func() {
		_ = session.Close()
		_ = running.Close()
	}, nil
}

// LocalTool describes a tool to an AI model.
type LocalTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"schema"`
}

// Describe returns the instructions and tools for a model. The workspace is not
// an argument here: a chat has one.
func (l *Local) Describe(ctx context.Context) (string, []LocalTool, error) {
	session, closeSession, err := l.connect(ctx, &server{backend: l.backend, logger: l.logger, local: &localCall{}}, "")
	if err != nil {
		return "", nil, err
	}
	defer closeSession()
	var out []LocalTool
	for t, err := range session.Tools(ctx, nil) {
		if err != nil {
			return "", nil, fmt.Errorf("list local tools: %w", err)
		}
		schema, ok := t.InputSchema.(map[string]any)
		if !ok {
			return "", nil, fmt.Errorf("tool %s has no object schema", t.Name)
		}
		if props, ok := schema["properties"].(map[string]any); ok {
			delete(props, "workspaceId")
		}
		b, err := json.Marshal(schema)
		if err != nil {
			return "", nil, fmt.Errorf("schema of tool %s: %w", t.Name, err)
		}
		out = append(out, LocalTool{Name: t.Name, Description: t.Description, Schema: b})
	}
	return session.InitializeResult().Instructions, out, nil
}

// Call runs a tool. An error means that it could not be called at all.
func (l *Local) Call(ctx context.Context, in LocalCall) (LocalResult, error) {
	state := &localCall{workspaceID: in.WorkspaceID, approval: in.Approval}
	session, closeSession, err := l.connect(ctx, &server{backend: l.backend, logger: l.logger, caller: in.Caller, local: state}, in.Model)
	if err != nil {
		return LocalResult{}, err
	}
	defer closeSession()
	args := in.Args
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: in.Tool, Arguments: args})
	if _, known := toolActions[in.Tool]; err != nil && !known {
		state.result.IsError, state.result.Text = true, "There is no tool with this name."
		return state.result, nil
	}
	if err != nil {
		return LocalResult{}, fmt.Errorf("call tool %s: %w", in.Tool, err)
	}
	var text strings.Builder
	for _, part := range res.Content {
		t, ok := part.(*mcp.TextContent)
		if !ok {
			return LocalResult{}, errors.New("the tool did not return text")
		}
		text.WriteString(t.Text)
	}
	state.result.Text, state.result.IsError = text.String(), res.IsError
	return state.result, nil
}

// mixed is what tells "Bearer x1Yz…" from "bearer authentication".
var mixed = regexp.MustCompile(`[0-9=]|[a-z][A-Z]`)

// HideCredentials replaces the credentials in a text of the person that can be
// recognized for certain, such as a bearer token, and reports whether there were any.
func HideCredentials(s string) (string, bool) {
	out := credentialValue.ReplaceAllStringFunc(s, func(m string) string {
		if scheme, value, ok := strings.Cut(m, " "); ok && !strings.HasPrefix(m, "-----") && !mixed.MatchString(value) {
			return scheme + " " + value
		}
		return hiddenMark
	})
	return out, out != s
}
