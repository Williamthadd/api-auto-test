package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/mcpserver"
)

// asUser authenticates an MCP client the way headerAuth expects.
type asUser string

func (u asUser) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Test-User", string(u))
	return http.DefaultTransport.RoundTrip(r)
}

// mcpClient is an AI tool connected to the real router.
type mcpClient struct {
	t       *testing.T
	session *mcp.ClientSession

	mu   sync.Mutex
	seen strings.Builder // everything the AI got to read
}

func connectMCP(t *testing.T, api *testAPI, user string) *mcpClient {
	t.Helper()
	srv := httptest.NewServer(api.handler)
	t.Cleanup(srv.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: srv.URL + "/api/mcp", HTTPClient: &http.Client{Transport: asUser(user)},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return &mcpClient{t: t, session: session}
}

// call runs a tool and returns its text and whether it is an error.
func (c *mcpClient) call(tool, args string) (string, bool) {
	c.t.Helper()
	res, err := c.session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(args)})
	if err != nil {
		c.t.Fatalf("%s: %v", tool, err)
	}
	var text strings.Builder
	for _, part := range res.Content {
		text.WriteString(part.(*mcp.TextContent).Text)
	}
	raw, _ := json.Marshal(res)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seen.Write(raw)
	return text.String(), res.IsError
}

func mcpOK[T any](c *mcpClient, tool, args string) (out T) {
	c.t.Helper()
	text, isErr := c.call(tool, args)
	if isErr {
		c.t.Fatalf("%s failed: %s", tool, text)
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		c.t.Fatalf("%s: %v in %s", tool, err, text)
	}
	return out
}

func (c *mcpClient) refused(tool, args string, wants ...string) {
	c.t.Helper()
	text, isErr := c.call(tool, args)
	if !isErr {
		c.t.Fatalf("%s should have been refused, got %s", tool, text)
	}
	for _, w := range wants {
		if !strings.Contains(text, w) {
			c.t.Errorf("%s: %q does not mention %q", tool, text, w)
		}
	}
}

type mcpAdded struct {
	Added    []struct{ ID uint64 }
	Skipped  []struct{ Name, Reason string }
	Warnings []string
}

func TestMCPCannotSend(t *testing.T) {
	// What the server can reach. A new method here needs a good look: nothing
	// may send a request, start a run or decrypt a secret.
	var methods []string
	for m := range reflect.TypeFor[mcpserver.Backend]().Methods() {
		methods = append(methods, m.Name)
	}
	if want := []string{"AddFlow", "AddRequests", "EditFlow", "EditRequest", "EnsureCollection", "FinishMCPActivity", "GetFlow", "GetRequest",
		"ListAuthProfiles", "ListEnvironments", "ListFlows", "ListRequests", "ListWorkspaces", "RemoveRequests", "ResolveActor", "StartMCPActivity", "Tree"}; !slices.Equal(methods, want) {
		t.Errorf("backend methods = %v, want %v", methods, want)
	}

	api := newTestAPI(t)
	c := connectMCP(t, api, "alice")
	var names []string
	for tool, err := range c.session.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, tool.Name)
		reads := strings.HasPrefix(tool.Name, "list_") || strings.HasPrefix(tool.Name, "get_")
		changes := strings.HasPrefix(tool.Name, "update_") || strings.HasPrefix(tool.Name, "delete_")
		if a := tool.Annotations; a.ReadOnlyHint != reads || *a.DestructiveHint != changes || *a.OpenWorldHint {
			t.Errorf("%s: annotations %+v", tool.Name, a)
		}
	}
	slices.Sort(names)
	if want := []string{"create_automation_test", "create_collection", "create_requests", "delete_requests", "get_automation_test", "get_request",
		"list_auth_profiles", "list_automation_tests", "list_environments", "list_requests", "update_automation_test", "update_request"}; !slices.Equal(names, want) {
		t.Errorf("tools = %v, want %v", names, want)
	}
	if !strings.Contains(c.session.InitializeResult().Instructions, "cannot send requests") {
		t.Error("the instructions do not say that requests are not sent")
	}
}

func TestMCPAccess(t *testing.T) {
	api := newTestAPI(t)
	ws := create[domain.Workspace](api, "alice", "/workspaces", map[string]any{"name": "A"})
	post := func(header, value string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set(header, value)
		rec := httptest.NewRecorder()
		api.handler.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := post("X-Other", "x"); code != http.StatusUnauthorized {
		t.Errorf("without a user: %d", code)
	}
	if code := post("Origin", "https://evil.example.test"); code != http.StatusForbidden {
		t.Errorf("from another website: %d", code)
	}

	bob := connectMCP(t, api, "bob") // no workspace at all
	bob.refused("list_requests", `{}`, "workspaceId")
	bob.refused("list_requests", fmt.Sprintf(`{"workspaceId":%d}`, ws.ID), "workspace not found")

	alice := connectMCP(t, api, "alice")
	col := mcpOK[struct{ ID uint64 }](alice, "create_collection", `{"name":"Orders"}`)
	api.do("bob", http.MethodGet, "/workspaces", nil).expect(http.StatusOK)
	api.do("alice", http.MethodPost, fmt.Sprintf("/workspaces/%d/members", ws.ID), map[string]any{"email": "bob@example.test", "role": "viewer"}).expect(http.StatusCreated)
	mcpOK[any](bob, "list_requests", `{}`)
	bob.refused("create_requests", fmt.Sprintf(`{"collectionId":%d,"requests":[{"name":"x","url":"https://example.test/x"}]}`, col.ID), "editor")
	bob.refused("create_collection", `{"name":"x"}`, "editor")

	second := create[domain.Workspace](api, "alice", "/workspaces", map[string]any{"name": "Second"})
	alice.refused("list_requests", `{}`, "workspaceId", `"Second"`)
	alice.refused("create_requests", fmt.Sprintf(`{"workspaceId":%d,"collectionId":%d,"requests":[{"name":"x","url":"https://example.test/x"}]}`, second.ID, col.ID), "collection not found")
}

func TestMCPRequests(t *testing.T) {
	api := newTestAPI(t)
	ws := create[domain.Workspace](api, "alice", "/workspaces", map[string]any{"name": "A"})
	base := fmt.Sprintf("/workspaces/%d", ws.ID)
	create[domain.Environment](api, "alice", base+"/environments", map[string]any{"name": "Dev", "variables": []map[string]any{{"key": "baseUrl", "value": "https://dev.example.test"}}})
	c := connectMCP(t, api, "alice")

	type collection struct {
		ID      uint64
		Created bool
	}
	col := mcpOK[collection](c, "create_collection", `{"name":"Orders"}`)
	if again := mcpOK[collection](c, "create_collection", `{"name":" orders "}`); !col.Created || again.Created || again.ID != col.ID {
		t.Errorf("collection twice: %+v, %+v", col, again)
	}
	sub := mcpOK[collection](c, "create_collection", fmt.Sprintf(`{"name":"Orders","parentId":%d}`, col.ID))
	if !sub.Created {
		t.Error("the same name in another place is another collection")
	}
	add := func(rest string) mcpAdded {
		t.Helper()
		return mcpOK[mcpAdded](c, "create_requests", fmt.Sprintf(`{"collectionId":%d,%s}`, col.ID, rest))
	}
	count := func() int { return len(get[domain.CollectionTree](api, "alice", base+"/collections").Requests) }

	const three = `"requests":[
		{"name":"List orders","url":"{{baseUrl}}/orders","queryParams":[{"key":"page","value":"1"},{"key":"old","value":"x","enabled":false}],"checks":[{"type":"jsonpath_equals","path":"$.ok","equals":{"a":[1,"b"]}}]},
		{"name":"Create order","method":"post","url":"{{baseUrl}}/orders","body":"{\"item\": \"{{itemId}}\"}"},
		{"name":"List orders again","url":"https://dev.example.test/orders/?page=2"},
		{"name":"Log in","method":"POST","url":"{{baseUrl}}/login","form":[{"key":"user","value":"ana"},{"key":"password","value":"{{password}}"}]}]`
	if p := add(`"preview":true,` + three); len(p.Added) != 3 || len(p.Skipped) != 1 || count() != 0 {
		t.Errorf("preview = %+v, stored %d", p, count())
	}
	first := add(three)
	if len(first.Added) != 3 || len(first.Skipped) != 1 || !strings.Contains(first.Skipped[0].Reason, "variantOf") || count() != 3 {
		t.Fatalf("first = %+v", first)
	}
	if len(first.Warnings) != 1 || !strings.Contains(first.Warnings[0], "itemId, password") || strings.Contains(first.Warnings[0], "baseUrl") {
		t.Errorf("warnings = %q", first.Warnings)
	}
	path := func(i int) string { return fmt.Sprintf("%s/requests/%d", base, first.Added[i].ID) }
	list, order, login := get[domain.Request](api, "alice", path(0)), get[domain.Request](api, "alice", path(1)), get[domain.Request](api, "alice", path(2))
	if len(list.QueryParams) != 2 || !list.QueryParams[0].Enabled || list.QueryParams[1].Enabled || string(list.Checks[0].Equals) != `{"a":[1,"b"]}` ||
		list.Settings != domain.DefaultRequestSettings() || list.AuthMode != domain.AuthModeInherit {
		t.Errorf("list = %+v", list)
	}
	if order.Method != "POST" || order.BodyType != domain.BodyJSON || *order.Body != `{"item": "{{itemId}}"}` {
		t.Errorf("order = %+v", order)
	}
	if login.BodyType != domain.BodyFormURLEncoded || len(login.Form) != 2 || !login.Form[1].Enabled {
		t.Errorf("login = %+v", login)
	}

	// The same call again adds nothing, wherever it is put.
	if again := add(three); len(again.Added) != 0 || len(again.Skipped) != 4 || !strings.Contains(again.Skipped[0].Reason, "already exists: request") {
		t.Errorf("again = %+v", again)
	}
	if other := mcpOK[mcpAdded](c, "create_requests", fmt.Sprintf(`{"collectionId":%d,"requests":[{"name":"x","url":"https://dev.example.test/orders"}]}`, sub.ID)); len(other.Added) != 0 {
		t.Errorf("another collection = %+v", other)
	}
	// A variant is wanted explicitly, and must differ.
	variant := fmt.Sprintf(`"requests":[{"name":"Page 9","url":"{{baseUrl}}/orders?page=9","variantOf":%d}]`, first.Added[0].ID)
	if v := add(variant); len(v.Added) != 1 {
		t.Errorf("variant = %+v", v)
	}
	if v := add(variant); len(v.Added) != 0 {
		t.Errorf("same variant twice = %+v", v)
	}
	if v := add(fmt.Sprintf(`"requests":[{"name":"x","url":"{{baseUrl}}/orders?page=8","variantOf":%d}]`, first.Added[2].ID)); len(v.Added) != 0 {
		t.Errorf("variant of an unrelated request = %+v", v)
	}

	// One bad request: nothing is stored.
	before := count()
	c.refused("create_requests", fmt.Sprintf(`{"collectionId":%d,"requests":[{"name":"ok","url":"https://example.test/new"},{"name":"","url":"nope"}]}`, col.ID), "requests[1].name", "requests[1].url")
	c.refused("create_requests", fmt.Sprintf(`{"collectionId":%d,"requests":[]}`, col.ID), "1 to 100")
	c.refused("create_requests", fmt.Sprintf(`{"collectionId":%d,"requests":[{"name":"x","url":"https://example.test/x","typo":1}]}`, col.ID), "typo")
	c.refused("create_requests", fmt.Sprintf(`{"collectionId":%d,"requests":[{"name":"x","url":"https://example.test/x","authProfileId":999}]}`, col.ID), "auth profile not found")
	if count() != before {
		t.Errorf("a refused call stored something")
	}

	// Parallel calls with the same request.
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			c.call("create_requests", fmt.Sprintf(`{"collectionId":%d,"requests":[{"name":"Parallel","url":"https://example.test/parallel"}]}`, col.ID))
		})
	}
	wg.Wait()
	if n := count(); n != before+1 {
		t.Errorf("parallel calls stored %d requests", n-before)
	}

	// Changes: only what is given.
	id := first.Added[1].ID
	mcpOK[any](c, "update_request", fmt.Sprintf(`{"id":%d,"name":"New order","headers":[{"key":"X-A","value":"1"}]}`, id))
	got := get[domain.Request](api, "alice", path(1))
	if got.Name != "New order" || len(got.Headers) != 1 || got.Method != "POST" || *got.Body != *order.Body || got.URL != order.URL {
		t.Errorf("after update = %+v", got)
	}
	mcpOK[any](c, "update_request", fmt.Sprintf(`{"id":%d,"headers":[],"bodyType":"none"}`, id))
	if got := get[domain.Request](api, "alice", path(1)); len(got.Headers) != 0 || got.Body != nil {
		t.Errorf("after clearing = %+v", got)
	}
	c.refused("update_request", fmt.Sprintf(`{"id":%d,"method":"GET"}`, id), "already exists", "List orders")
	c.refused("update_request", `{"id":999999,"name":"x"}`, "request not found")
	c.refused("update_request", fmt.Sprintf(`{"id":%d,"url":""}`, id), "url")
	if got := get[domain.Request](api, "alice", path(1)); got.Method != "POST" {
		t.Errorf("a refused update changed the request: %+v", got)
	}

	// Deleting.
	create[domain.Flow](api, "alice", base+"/flows", map[string]any{"name": "Nightly", "nodes": []map[string]any{{"id": "a", "requestId": id}}, "edges": []any{}})
	del := func(id uint64, name string) string {
		return fmt.Sprintf(`{"requests":[{"id":%d,"name":%q}]}`, id, name)
	}
	c.refused("delete_requests", del(id, "New order"), "Nightly")
	c.refused("delete_requests", del(first.Added[0].ID, "Log in"), "List orders")
	c.refused("delete_requests", fmt.Sprintf(`{"requests":[{"id":%d,"name":"Log in"},{"id":999999,"name":"x"}]}`, first.Added[2].ID), "requests[1].id")
	before = count()
	mcpOK[any](c, "delete_requests", del(first.Added[2].ID, "Log in"))
	api.do("alice", http.MethodGet, path(2), nil).expect(http.StatusNotFound)
	if count() != before-1 {
		t.Error("more or less than one request was deleted")
	}

	// What the AI did is in the audit log; nothing was run.
	var log strings.Builder
	for _, e := range get[listResponse[domain.AuditEntry]](api, "alice", base+"/audit-logs?limit=100").Items {
		log.WriteString(e.Action + " ")
	}
	for _, a := range []string{domain.AuditMCPCollectionCreate, domain.AuditMCPRequestCreate, domain.AuditMCPRequestUpdate, domain.AuditMCPRequestDelete} {
		if !strings.Contains(log.String(), a) {
			t.Errorf("%s is missing in the audit log: %s", a, log.String())
		}
	}
	var runs int
	if err := api.db.QueryRow("SELECT COUNT(*) FROM runs").Scan(&runs); err != nil || runs != 0 {
		t.Errorf("runs = %d, %v", runs, err)
	}
}

func TestMCPShowsNoCredentials(t *testing.T) {
	api := newTestAPI(t)
	ws := create[domain.Workspace](api, "alice", "/workspaces", map[string]any{"name": "A"})
	base := fmt.Sprintf("/workspaces/%d", ws.ID)
	n := 0
	canary := func() string { n++; return fmt.Sprintf("CANARY-%d", n) }

	create[domain.AuthProfile](api, "alice", base+"/auth-profiles", map[string]any{"name": "Basic", "type": "basic",
		"config": map[string]any{"username": canary()}, "secrets": map[string]any{"password": canary()}})
	create[domain.AuthProfile](api, "alice", base+"/auth-profiles", map[string]any{"name": "Login", "type": "login_flow", "secrets": map[string]any{"password": canary()},
		"config": map[string]any{"request": map[string]any{"method": "POST", "url": "https://example.test/login?k=" + canary(), "bodyType": "json", "body": `{"password":"` + canary() + `"}`},
			"extract": map[string]any{"from": "json", "path": "$.token"}, "apply": map[string]any{"as": "bearer"}, "scope": "once"}})
	create[domain.AuthProfile](api, "alice", base+"/auth-profiles", map[string]any{"name": "Client", "type": "oauth2_password",
		"config":  map[string]any{"tokenUrl": "https://example.test/token", "clientId": canary(), "username": canary(), "clientAuth": "body", "extraParams": []map[string]any{{"key": "x", "value": canary(), "enabled": true}}},
		"secrets": map[string]any{"password": canary(), "clientSecret": canary()}})
	create[domain.Environment](api, "alice", base+"/environments", map[string]any{"name": "Dev", "variables": []map[string]any{
		{"key": "token", "value": canary(), "isSecret": true}, {"key": "db_password", "value": canary()}, {"key": "baseUrl", "value": "https://u:" + canary() + "@example.test"}}})
	col := create[domain.Collection](api, "alice", base+"/collections", map[string]any{"name": "C", "hooksScript": "// " + canary()})
	header, form, body := "Bearer "+canary(), canary(), `{"user":"ana","password":"`+canary()+`","list":[{"token":"`+canary()+`"}]}`
	req := func(over map[string]any) domain.Request {
		in := map[string]any{"collectionId": col.ID, "name": "R", "method": "POST", "url": "https://example.test/a?api_key=" + canary(),
			"headers":     []map[string]any{{"key": "Authorization", "value": header, "enabled": true}, {"key": "X-Api-Key", "value": canary(), "enabled": false}},
			"cookies":     []map[string]any{{"key": "session", "value": canary(), "enabled": true}},
			"queryParams": []map[string]any{{"key": "access_token", "value": canary(), "enabled": true}},
			"hooksScript": "// " + canary(), "fileScript": map[string]any{"language": "python", "source": "# " + canary()}}
		for k, v := range over {
			in[k] = v
		}
		return create[domain.Request](api, "alice", base+"/requests", in)
	}
	jsonReq := req(map[string]any{"bodyType": "json", "body": body, "checks": []map[string]any{{"type": "jsonpath_equals", "path": "$.password", "equals": canary()}, {"type": "body_contains", "contains": "token=" + canary()}}})
	formReq := req(map[string]any{"url": "https://ana:" + canary() + "@example.test/b", "bodyType": "multipart", "form": []map[string]any{
		{"key": "user", "value": "ana", "enabled": true, "type": "text"}, {"key": "password", "value": form, "enabled": true, "type": "text"},
		{"key": "f", "type": "file", "fileName": "a.txt", "contentBase64": "Q0FOQVJZ", "enabled": true}}})
	rawReq := req(map[string]any{"url": "https://example.test/c", "bodyType": "raw", "body": "user=ana&password=" + canary()})
	gqlReq := req(map[string]any{"url": "https://example.test/graphql", "protocol": "graphql", "fileScript": nil, "graphql": map[string]any{"query": `mutation In { login(password: "` + canary() + `") { ok } }`, "variables": `{"token":"` + canary() + `"}`}})
	wsReq := req(map[string]any{"url": "wss://example.test/ws", "protocol": "websocket", "fileScript": nil, "ws": map[string]any{"subprotocols": []string{}, "sessionMode": "steps",
		"steps": []map[string]any{{"type": "send", "payloadType": "json", "payload": `{"token":"` + canary() + `"}`}}}})

	c := connectMCP(t, api, "alice")
	for _, tool := range []string{"list_requests", "list_environments", "list_auth_profiles"} {
		mcpOK[any](c, tool, `{}`)
	}
	for _, r := range []domain.Request{jsonReq, formReq, rawReq, gqlReq, wsReq} {
		mcpOK[any](c, "get_request", fmt.Sprintf(`{"id":%d}`, r.ID))
		// Refused and skipped changes name the request too.
		mcpOK[mcpAdded](c, "create_requests", fmt.Sprintf(`{"collectionId":%d,"requests":[{"name":"copy","method":%q,"url":"https://example.test/a"}]}`, col.ID, r.Method))
		mcpOK[any](c, "update_request", fmt.Sprintf(`{"id":%d,"timeoutMs":5000}`, r.ID))
	}
	c.refused("update_request", fmt.Sprintf(`{"id":%d,"url":"https://example.test/a"}`, rawReq.ID), "already exists")
	if seen := c.seen.String(); strings.Contains(seen, "CANARY") || strings.Contains(seen, "Q0FOQVJZ") {
		at := strings.Index(seen, "CANARY")
		t.Fatalf("a credential was shown: …%s…", seen[max(0, at-200):min(len(seen), at+40)])
	}
	if !strings.Contains(c.seen.String(), "[[hidden]]") {
		t.Fatal("nothing was hidden: the test does not test anything")
	}

	// Automation tests show their requests, and texts of their own.
	flow := create[domain.Flow](api, "alice", base+"/flows", map[string]any{"name": "token=" + canary(),
		"nodes": []map[string]any{{"id": "a", "requestId": jsonReq.ID}, {"id": "b", "requestId": formReq.ID, "x": 320}},
		"edges": []map[string]any{{"id": "e", "source": "a", "target": "b", "mappings": []map[string]any{
			{"from": "header", "path": "X-A", "to": "query", "name": "password=" + canary()}, {"from": "cookie", "path": "password:" + canary(), "to": "variable", "name": "v"}}}}})
	mcpOK[any](c, "list_automation_tests", `{}`)
	mcpOK[any](c, "get_automation_test", fmt.Sprintf(`{"id":%d}`, flow.ID))
	mcpOK[any](c, "create_automation_test", fmt.Sprintf(`{"name":"T","steps":[{"id":"a","requestId":%d},{"id":"b","requestId":%d}]}`, jsonReq.ID, rawReq.ID))
	mcpOK[any](c, "update_automation_test", fmt.Sprintf(`{"id":%d,"steps":[{"id":"a","requestId":%d},{"id":"b","requestId":%d,"retries":1}]}`, flow.ID, jsonReq.ID, formReq.ID))
	mcpOK[any](c, "update_automation_test", fmt.Sprintf(`{"id":%d,"name":"Plain"}`, flow.ID))
	if seen := c.seen.String(); strings.Contains(seen, "CANARY") {
		at := strings.Index(seen, "CANARY")
		t.Fatalf("an automation test showed a credential: …%s…", seen[max(0, at-200):min(len(seen), at+40)])
	}
	for _, f := range get[listResponse[domain.Flow]](api, "alice", base+"/flows").Items {
		api.do("alice", http.MethodDelete, fmt.Sprintf("%s/flows/%d", base, f.ID), nil).expect(http.StatusNoContent)
	}

	// A change that does not touch the credentials keeps them.
	same := func(r domain.Request) {
		t.Helper()
		got := get[domain.Request](api, "alice", fmt.Sprintf("%s/requests/%d", base, r.ID))
		got.Timestamps, got.Settings, r.Timestamps, r.Settings = domain.Timestamps{}, domain.RequestSettings{}, domain.Timestamps{}, domain.RequestSettings{}
		if !reflect.DeepEqual(got, r) {
			t.Errorf("changed:\n got %+v\nwant %+v", got, r)
		}
	}
	for _, r := range []domain.Request{jsonReq, formReq, rawReq, gqlReq, wsReq} {
		same(r)
		// Writing back exactly what was shown changes nothing either.
		shown := mcpOK[map[string]any](c, "get_request", fmt.Sprintf(`{"id":%d}`, r.ID))
		for _, k := range []string{"collectionId", "notes", "credentials"} {
			delete(shown, k)
		}
		b, _ := json.Marshal(shown)
		mcpOK[any](c, "update_request", string(b))
		same(r)
	}

	// Parts around a credential can be changed.
	mcpOK[any](c, "update_request", fmt.Sprintf(`{"id":%d,"headers":[{"key":"Accept","value":"x"},{"key":"authorization","value":"[[hidden]]"}],"body":"{\"password\":\"[[hidden]]\",\"user\":\"budi\"}"}`, jsonReq.ID))
	got := get[domain.Request](api, "alice", fmt.Sprintf("%s/requests/%d", base, jsonReq.ID))
	var stored struct{ User, Password string }
	if err := json.Unmarshal([]byte(*got.Body), &stored); err != nil || stored.User != "budi" || !strings.HasPrefix(stored.Password, "CANARY-") || got.Headers[1].Value != header {
		t.Errorf("after a partial change: %s, %+v", *got.Body, got.Headers)
	}
	// A mark without a stored value behind it is refused, never stored.
	for _, args := range []string{`"headers":[{"key":"X-New","value":"[[hidden]]"}]`, `"body":"{\"other\":\"[[hidden]]\"}"`, `"body":"{\"list\":[{\"token\":\"[[hidden]]\"},{}]}"`, `"url":"https://example.test/a?x=[[hidden]]"`} {
		c.refused("update_request", fmt.Sprintf(`{"id":%d,%s}`, jsonReq.ID, args), "credential you were not shown")
	}
	c.refused("create_requests", fmt.Sprintf(`{"collectionId":%d,"requests":[{"name":"x","url":"https://example.test/n","headers":[{"key":"Authorization","value":"[[hidden]]"}]}]}`, col.ID), "requests[0].headers[0].value")
	if added := mcpOK[mcpAdded](c, "create_requests", fmt.Sprintf(`{"collectionId":%d,"requests":[{"name":"lit","url":"https://example.test/lit","headers":[{"key":"Authorization","value":"Bearer CANARY-written"}]}]}`, col.ID)); len(added.Warnings) != 1 || !strings.Contains(added.Warnings[0], "Authorization") {
		t.Errorf("warnings = %q", added.Warnings)
	}
	if strings.Contains(c.seen.String(), "CANARY") {
		t.Error("a credential was shown by the last calls")
	}

	// The activity log shows none either: not of what was added, changed and
	// deleted, and not of what the AI wrote in calls that were refused.
	for _, v := range []string{"CANARY-new", "CANARY-newer"} {
		mcpOK[any](c, "update_request", fmt.Sprintf(`{"id":%d,"headers":[{"key":"Authorization","value":"Bearer %s"}],"body":"{\"password\":\"%s\"}"}`, jsonReq.ID, v, v))
	}
	c.refused("create_requests", fmt.Sprintf(`{"collectionId":%d,"requests":[{"name":"x","url":"https://example.test/n","headers":"CANARY-wrong-type"}]}`, col.ID))
	c.refused("create_requests", fmt.Sprintf(`{"collectionId":%d,"requests":[{"name":"token=CANARY-name","url":"nope","headers":[{"key":"Authorization","value":"CANARY-refused"}]}]}`, col.ID))
	c.refused("delete_requests", `{"requests":[{"id":999999,"name":"password: CANARY-name"}]}`)
	for _, r := range []domain.Request{jsonReq, formReq, rawReq, gqlReq, wsReq} {
		mcpOK[any](c, "delete_requests", fmt.Sprintf(`{"requests":[{"id":%d,"name":"R"}]}`, r.ID))
	}
	log := activityText(t, api, ws.ID)
	if strings.Contains(log, "CANARY") || strings.Contains(log, "Q0FOQVJZ") {
		at := max(strings.Index(log, "CANARY"), strings.Index(log, "Q0FOQVJZ"))
		t.Fatalf("a credential is in the activity log: …%s…", log[max(0, at-300):min(len(log), at+40)])
	}
	if n := strings.Count(log, `"outcome": "deleted"`); n != 5 || !strings.Contains(log, `"hidden": true`) || !strings.Contains(log, "[[hidden]]") {
		t.Errorf("the activity log lacks what was done (%d deleted)", n)
	}
}
