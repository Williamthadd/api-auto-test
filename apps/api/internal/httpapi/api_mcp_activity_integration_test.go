package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// activityText returns every stored row of the activity log as text.
func activityText(t *testing.T, api *testAPI, workspaceID uint64) string {
	t.Helper()
	rows, err := api.db.Query("SELECT CONCAT_WS('|', tool, action, status, summary, client, detail) FROM mcp_activities WHERE workspace_id = ? ORDER BY id", workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out strings.Builder
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out.WriteString(s + "\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestMCPActivityLog(t *testing.T) {
	api := newTestAPI(t)
	ws := create[domain.Workspace](api, "alice", "/workspaces", map[string]any{"name": "A"})
	base := fmt.Sprintf("/workspaces/%d", ws.ID)
	list := func(query string) activityPage {
		t.Helper()
		return get[activityPage](api, "alice", base+"/mcp-activities"+query)
	}
	if p := list(""); p.Total != 0 || p.Items == nil || p.Page != 1 || p.PageSize != 50 {
		t.Errorf("empty log = %+v", p)
	}
	profile := create[domain.AuthProfile](api, "alice", base+"/auth-profiles", map[string]any{"name": "Admin login", "type": "basic", "config": map[string]any{"username": "ana"}, "secrets": map[string]any{"password": "x"}})

	c := connectMCP(t, api, "alice")
	// last checks the newest entry and returns its details.
	n := int64(0)
	last := func(tool string, action domain.MCPAction, status domain.MCPStatus, summary string) domain.MCPActivityDetail {
		t.Helper()
		n++
		p := list("?limit=1")
		if p.Total != n || len(p.Items) != 1 {
			t.Fatalf("%s: %d entries, want %d", tool, p.Total, n)
		}
		a := p.Items[0]
		if a.Tool != tool || a.Action != action || a.Status != status || !strings.Contains(a.Summary, summary) {
			t.Errorf("entry = %s %s %s %q\nwant    %s %s %s %q", a.Tool, a.Action, a.Status, a.Summary, tool, action, status, summary)
		}
		if a.Client != "test/1" && !strings.Contains(a.Client, "Go-http-client") || a.DurationMs == nil || a.UserID == nil || a.Detail != nil {
			t.Errorf("%s: entry = %+v", tool, a)
		}
		return *get[domain.MCPActivity](api, "alice", fmt.Sprintf("%s/mcp-activities/%d", base, a.ID)).Detail
	}
	change := func(d domain.MCPActivityDetail, item int, field string) domain.MCPChange {
		t.Helper()
		if item < len(d.Items) {
			for _, c := range d.Items[item].Changes {
				if c.Field == field {
					return c
				}
			}
		}
		t.Errorf("no change of %s in %+v", field, d)
		return domain.MCPChange{}
	}

	// Adding.
	col := mcpOK[struct{ ID uint64 }](c, "create_collection", `{"name":"Orders"}`)
	if d := last("create_collection", domain.MCPCreate, domain.MCPDone, `Created the collection "Orders"`); len(d.Items) != 1 || d.Items[0].ID != col.ID || d.Items[0].Outcome != domain.MCPItemCreated {
		t.Errorf("collection = %+v", d)
	}
	mcpOK[any](c, "create_collection", `{"name":"orders"}`)
	last("create_collection", domain.MCPCreate, domain.MCPUnchanged, `The collection "Orders" exists already`)

	requests := fmt.Sprintf(`"collectionId":%d,"requests":[
		{"name":"List","url":"https://example.test/orders","queryParams":[{"key":"page","value":"1"},{"key":"old","value":"2","enabled":false}]},
		{"name":"Create","method":"POST","url":"https://example.test/orders","body":"{\"item\":\"{{item}}\"}","authProfileId":%d},
		{"name":"Same","url":"https://example.test/orders?page=1"}]`, col.ID, profile.ID)
	mcpOK[any](c, "create_requests", `{"preview":true,`+requests+`}`)
	if d := last("create_requests", domain.MCPCreate, domain.MCPUnchanged, `Preview, nothing saved: would add "List", "Create"; skipped 1 request`); d.Items[0].Outcome != domain.MCPItemWouldBeNew {
		t.Errorf("preview = %+v", d)
	}
	stored := mcpOK[mcpAdded](c, "create_requests", `{`+requests+`}`).Added
	d := last("create_requests", domain.MCPCreate, domain.MCPDone, `Added "List", "Create" to "Orders"; skipped 1 request that exists already`)
	if len(d.Items) != 3 || d.Items[0].ID != stored[0].ID || d.Items[0].URL != "https://example.test/orders?page=1" || d.Items[1].Method != "POST" ||
		d.Items[2].Outcome != domain.MCPItemSkipped || d.Items[2].ID != stored[0].ID || !strings.Contains(d.Items[2].Reason, `"List"`) || len(d.Warnings) != 1 {
		t.Errorf("added = %+v", d)
	}
	if got := change(d, 0, "params"); got.After != "page: 1\nold: 2 (off)" || got.Before != "" {
		t.Errorf("params = %+v", got)
	}
	if got := change(d, 1, "auth"); got.After != fmt.Sprintf(`profile "Admin login" (id %d)`, profile.ID) {
		t.Errorf("auth = %+v", got)
	}
	if len(d.Items[0].Changes) != 1 {
		t.Errorf("defaults are listed: %+v", d.Items[0].Changes)
	}
	mcpOK[any](c, "create_requests", `{`+requests+`}`)
	last("create_requests", domain.MCPCreate, domain.MCPUnchanged, "Added nothing: 3 requests that exist already")

	// Reading.
	mcpOK[any](c, "list_requests", `{}`)
	last("list_requests", domain.MCPRead, domain.MCPDone, "Listed 2 requests in 1 collection")
	mcpOK[any](c, "list_environments", `{}`)
	last("list_environments", domain.MCPRead, domain.MCPDone, "Listed the variables of 0 environments")
	mcpOK[any](c, "list_auth_profiles", `{}`)
	last("list_auth_profiles", domain.MCPRead, domain.MCPDone, "Listed 1 auth profile: names and types only")
	mcpOK[any](c, "get_request", fmt.Sprintf(`{"id":%d}`, stored[0].ID))
	if d := last("get_request", domain.MCPRead, domain.MCPDone, `Read the request "List"`); d.Items[0].ID != stored[0].ID || d.Items[0].Outcome != domain.MCPItemRead {
		t.Errorf("read = %+v", d)
	}

	// Changing.
	mcpOK[any](c, "update_request", fmt.Sprintf(`{"id":%d,"name":"New order","headers":[{"key":"Authorization","value":"secret-1"}],"timeoutMs":5000,"authMode":"none"}`, stored[1].ID))
	d = last("update_request", domain.MCPUpdate, domain.MCPDone, `Changed the request "Create": name, headers, timeout (ms), auth`)
	if got := change(d, 0, "name"); got.Before != "Create" || got.After != "New order" || got.Hidden {
		t.Errorf("name = %+v", got)
	}
	if got := change(d, 0, "timeout (ms)"); got.Before != "30000" || got.After != "5000" {
		t.Errorf("timeout = %+v", got)
	}
	mcpOK[any](c, "update_request", fmt.Sprintf(`{"id":%d,"headers":[{"key":"Authorization","value":"secret-2"}]}`, stored[1].ID))
	if got := change(last("update_request", domain.MCPUpdate, domain.MCPDone, ": headers"), 0, "headers"); !got.Hidden || got.After != "Authorization: [[hidden]]" {
		t.Errorf("a new credential = %+v", got)
	}
	mcpOK[any](c, "update_request", fmt.Sprintf(`{"id":%d,"timeoutMs":5000}`, stored[1].ID))
	last("update_request", domain.MCPUpdate, domain.MCPUnchanged, `Saved the request "New order" as it was`)

	// Refused, by the app and before it.
	c.refused("update_request", fmt.Sprintf(`{"id":%d,"method":"GET"}`, stored[1].ID))
	if d := last("update_request", domain.MCPUpdate, domain.MCPRefused, `Tried to change the request "New order": A request with this method and address already exists`); !strings.Contains(d.Error, `"List"`) {
		t.Errorf("refused = %+v", d)
	}
	c.refused("delete_requests", fmt.Sprintf(`{"requests":[{"id":%d,"name":"Wrong"}]}`, stored[0].ID))
	last("delete_requests", domain.MCPDelete, domain.MCPRefused, `Tried to delete "Wrong": validation failed`)
	c.refused("delete_requests", `{"requests":[]}`)
	last("delete_requests", domain.MCPDelete, domain.MCPRefused, "Tried to delete 0 requests")
	c.refused("get_request", `{"id":"x"}`)
	last("get_request", domain.MCPRead, domain.MCPRefused, "did not have the right form")
	for tool, logged := range map[string]string{"send_request": "send_request", "bad name\n": "unknown"} {
		if _, err := c.session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(`{"id":1}`)}); err == nil {
			t.Errorf("%q exists", tool)
		}
		last(logged, domain.MCPUnknown, domain.MCPRefused, fmt.Sprintf("Tried to use %q, which does not exist here", logged))
	}

	// Deleting keeps what was deleted.
	mcpOK[any](c, "delete_requests", fmt.Sprintf(`{"requests":[{"id":%d,"name":"New order"}]}`, stored[1].ID))
	d = last("delete_requests", domain.MCPDelete, domain.MCPDone, `Deleted "New order"`)
	if got := change(d, 0, "body"); got.Before != `{"item":"{{item}}"}` || got.After != "" {
		t.Errorf("deleted body = %+v", got)
	}

	// Filters and pages.
	changed, reads, problems := list("?filter=changes"), list("?filter=reads"), list("?filter=problems")
	if changed.Total != 5 || reads.Total != 5 || problems.Total != 6 {
		t.Errorf("changes %d, reads %d, problems %d", changed.Total, reads.Total, problems.Total)
	}
	if p := list("?filter=changes&page=2&limit=3"); len(p.Items) != 2 || p.Total != 5 || p.Items[0].ID >= changed.Items[2].ID {
		t.Errorf("second page = %+v", p)
	}
	for _, q := range []string{"?filter=x", "?page=0", "?limit=0", "?limit=101"} {
		if code := api.do("alice", http.MethodGet, base+"/mcp-activities"+q, nil).Code; code != http.StatusBadRequest && code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", q, code)
		}
	}

	// Members can read the log, others cannot, and an entry belongs to one workspace.
	entry := fmt.Sprintf("/mcp-activities/%d", changed.Items[0].ID)
	other := create[domain.Workspace](api, "bob", "/workspaces", map[string]any{"name": "B"})
	api.do("bob", http.MethodGet, base+"/mcp-activities", nil).expect(http.StatusNotFound)
	api.do("bob", http.MethodGet, base+entry, nil).expect(http.StatusNotFound)
	api.do("bob", http.MethodGet, fmt.Sprintf("/workspaces/%d%s", other.ID, entry), nil).expect(http.StatusNotFound)
	api.do("alice", http.MethodPost, base+"/members", map[string]any{"email": "bob@example.test", "role": "viewer"}).expect(http.StatusCreated)
	api.do("bob", http.MethodGet, base+entry, nil).expect(http.StatusOK)
	// What a viewer's AI may not do is recorded too.
	connectMCP(t, api, "bob").refused("create_collection", fmt.Sprintf(`{"workspaceId":%d,"name":"x"}`, ws.ID), "editor")
	last("create_collection", domain.MCPCreate, domain.MCPRefused, `Tried to create the collection "x"`)
}

// With several workspaces a call has to name one. A call that does not is
// refused, and shown in all of them without what it was about.
func TestMCPActivityWithoutWorkspace(t *testing.T) {
	api := newTestAPI(t)
	var bases []string
	for _, name := range []string{"Private plans", "Shared"} {
		ws := create[domain.Workspace](api, "alice", "/workspaces", map[string]any{"name": name})
		bases = append(bases, fmt.Sprintf("/workspaces/%d/mcp-activities", ws.ID))
	}
	foreign := create[domain.Workspace](api, "bob", "/workspaces", map[string]any{"name": "Bob's"})
	c := connectMCP(t, api, "alice")
	c.refused("create_requests", `{"collectionId":1,"requests":[{"name":"Hush","url":"https://example.test/hush"}]}`, "workspaceId", `"Private plans"`)
	c.refused("list_requests", fmt.Sprintf(`{"workspaceId":%d}`, foreign.ID), "workspace not found")
	if _, err := c.session.CallTool(t.Context(), &mcp.CallToolParams{Name: "send_request", Arguments: json.RawMessage(`{}`)}); err == nil {
		t.Error("send_request exists")
	}
	want := []string{
		`send_request unknown refused Tried to use "send_request", which does not exist here`,
		`list_requests read refused Tried to list the requests: the AI did not name one of your workspaces`,
		`create_requests create refused Tried to add requests: the AI did not name one of your workspaces`,
	}
	for _, base := range bases {
		var got []string
		for _, a := range get[activityPage](api, "alice", base).Items {
			got = append(got, fmt.Sprintf("%s %s %s %s", a.Tool, a.Action, a.Status, a.Summary))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s = %q", base, got)
		}
	}
	if n := get[activityPage](api, "bob", fmt.Sprintf("/workspaces/%d/mcp-activities", foreign.ID)).Total; n != 0 {
		t.Errorf("%d entries in the workspace of somebody else", n)
	}

	// With a workspace the call is in that one only.
	mcpOK[any](c, "list_requests", fmt.Sprintf(`{"workspaceId":%s}`, strings.Split(bases[1], "/")[2]))
	if a, b := get[activityPage](api, "alice", bases[0]).Total, get[activityPage](api, "alice", bases[1]).Total; a != 3 || b != 4 {
		t.Errorf("entries = %d and %d", a, b)
	}
}

// Nothing may happen that is not in the log.
func TestMCPNothingUnrecorded(t *testing.T) {
	api := newTestAPI(t)
	ws := create[domain.Workspace](api, "alice", "/workspaces", map[string]any{"name": "A"})
	base := fmt.Sprintf("/workspaces/%d", ws.ID)
	c := connectMCP(t, api, "alice")
	exec := func(q string) {
		t.Helper()
		if _, err := api.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	collections := func() int { return len(get[domain.CollectionTree](api, "alice", base+"/collections").Collections) }

	// The log cannot be written: the call is refused before it does anything.
	exec("RENAME TABLE mcp_activities TO away")
	c.refused("create_collection", `{"name":"Unrecorded"}`, "Nothing was done")
	c.refused("list_requests", `{}`, "Nothing was done")
	exec("RENAME TABLE away TO mcp_activities")
	if collections() != 0 {
		t.Error("something was created without a record")
	}

	// A call that never ended is shown as interrupted, once it cannot be running any more.
	mcpOK[any](c, "create_collection", `{"name":"A"}`)
	mcpOK[any](c, "create_collection", `{"name":"B"}`)
	exec("UPDATE mcp_activities SET status = 'started', duration_ms = NULL, detail = NULL")
	exec("UPDATE mcp_activities SET created_at = created_at - INTERVAL 5 MINUTE ORDER BY id LIMIT 1")
	items := get[activityPage](api, "alice", base+"/mcp-activities?filter=changes").Items
	if len(items) != 2 || items[0].Status != domain.MCPStarted || items[1].Status != domain.MCPInterrupted || items[1].DurationMs != nil {
		t.Fatalf("unfinished = %+v", items)
	}
	if d := get[domain.MCPActivity](api, "alice", fmt.Sprintf("%s/mcp-activities/%d", base, items[1].ID)).Detail; d == nil || len(d.Items) != 0 {
		t.Errorf("details of an unfinished call = %+v", d)
	}
}
