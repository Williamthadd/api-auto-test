package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

type mcpTest struct {
	ID    uint64
	Name  string
	Steps []struct {
		ID        string
		Name      string
		URL       string
		Enabled   *bool
		OnFailure string
		Retries   int
		Inputs    []struct {
			FromStep, From, Path, To, Name string
			Seen                           bool
		}
	}
}

type mcpSavedTest struct {
	Saved    mcpTest
	Warnings []string
}

func TestMCPAutomationTests(t *testing.T) {
	api := newTestAPI(t)
	ws := create[domain.Workspace](api, "alice", "/workspaces", map[string]any{"name": "A"})
	base := fmt.Sprintf("/workspaces/%d", ws.ID)
	c := connectMCP(t, api, "alice")
	col := mcpOK[struct{ ID uint64 }](c, "create_collection", `{"name":"Orders"}`)
	ids := mcpOK[mcpAdded](c, "create_requests", fmt.Sprintf(`{"collectionId":%d,"requests":[
		{"name":"Log in","method":"POST","url":"https://example.test/login","body":"{\"user\":\"ana\"}"},
		{"name":"Create order","method":"POST","url":"https://example.test/orders","body":"{\"item\":1}"},
		{"name":"Show order","url":"https://example.test/orders/{{orderId}}"},
		{"name":"Stream","protocol":"websocket","url":"wss://example.test/ws","websocket":{"steps":[{"type":"send","payloadType":"text","payload":"x"}]}}]}`, col.ID)).Added
	last := func(status domain.MCPStatus, summary string) domain.MCPActivityDetail {
		t.Helper()
		a := get[activityPage](api, "alice", base+"/mcp-activities?limit=1").Items[0]
		if a.Status != status || !strings.Contains(a.Summary, summary) {
			t.Errorf("entry = %s %q, want %s %q", a.Status, a.Summary, status, summary)
		}
		return *get[domain.MCPActivity](api, "alice", fmt.Sprintf("%s/mcp-activities/%d", base, a.ID)).Detail
	}
	steps := func(login string) string {
		return fmt.Sprintf(`"steps":[{"id":"login","requestId":%d},
			{"id":"create","requestId":%d,"retries":2,"inputs":[{"fromStep":"login","from":"body","path":"$.token","to":"variable","name":"token"%s},{"fromStep":"login","from":"status","to":"body","name":"code"}]},
			{"id":"show","requestId":%d,"inputs":[{"fromStep":"create","from":"body","path":"$.id","to":"variable","name":"orderId","seen":true}]}]`, ids[0].ID, ids[1].ID, login, ids[2].ID)
	}

	made := mcpOK[mcpSavedTest](c, "create_automation_test", `{"name":"Order","`+strings.TrimPrefix(steps(""), `"`)+`}`)
	if len(made.Saved.Steps) != 3 || made.Saved.Steps[2].Name != "Show order" || made.Saved.Steps[1].Retries != 2 {
		t.Errorf("created = %+v", made)
	}
	if len(made.Warnings) != 1 || !strings.Contains(made.Warnings[0], `body $.token in step "Create order"`) || strings.Contains(made.Warnings[0], "$.id") || strings.Contains(made.Warnings[0], "status") {
		t.Errorf("warnings = %q", made.Warnings)
	}
	d := last(domain.MCPDone, `Created the automation test "Order" with 3 steps`)
	want := "1. Log in (POST https://example.test/login)\n2. Create order (POST https://example.test/orders), up to 2 retries every 1000 ms\n" +
		"   variable token = body $.token of step 1 (not checked)\n   body code = status of step 1\n" +
		"3. Show order (GET https://example.test/orders/{{orderId}})\n   variable orderId = body $.id of step 2"
	if len(d.Items) != 1 || d.Items[0].Type != "flow" || d.Items[0].ID != made.Saved.ID || d.Items[0].Changes[0].After != want || len(d.Warnings) != 1 {
		t.Errorf("logged = %+v\nwant steps\n%s", d, want)
	}
	path := fmt.Sprintf("%s/flows/%d", base, made.Saved.ID)
	stored := get[domain.Flow](api, "alice", path)
	if len(stored.Edges) != 2 || !stored.Edges[0].Mappings[0].Unverified || stored.Edges[0].Mappings[1].Unverified || stored.Edges[1].Mappings[0].Unverified {
		t.Errorf("stored = %+v", stored.Edges)
	}

	// What is not mentioned stays.
	renamed := mcpOK[mcpSavedTest](c, "update_automation_test", fmt.Sprintf(`{"id":%d,"name":"Orders"}`, made.Saved.ID)).Saved
	if renamed.Name != "Orders" || len(renamed.Steps) != 3 || len(renamed.Steps[1].Inputs) != 2 {
		t.Errorf("renamed = %+v", renamed)
	}
	last(domain.MCPDone, `Changed the automation test "Order": name`)
	mcpOK[any](c, "update_automation_test", fmt.Sprintf(`{"id":%d,%s}`, made.Saved.ID, steps("")))
	last(domain.MCPUnchanged, `Saved the automation test "Orders" as it was`)
	mcpOK[any](c, "update_automation_test", fmt.Sprintf(`{"id":%d,%s}`, made.Saved.ID, steps(`,"seen":true`)))
	if d := last(domain.MCPDone, `"Orders": steps`); len(d.Warnings) != 0 || !strings.Contains(d.Items[0].Changes[0].Before, "(not checked)") || strings.Contains(d.Items[0].Changes[0].After, "(not checked)") {
		t.Errorf("checked = %+v", d)
	}

	listed := mcpOK[struct {
		AutomationTests []struct {
			Name  string
			Steps int
		}
	}](c, "list_automation_tests", `{}`).AutomationTests
	if len(listed) != 1 || listed[0].Name != "Orders" || listed[0].Steps != 3 {
		t.Errorf("listed = %+v", listed)
	}
	last(domain.MCPDone, "Listed 1 automation test")
	if shown := mcpOK[mcpTest](c, "get_automation_test", fmt.Sprintf(`{"id":%d}`, made.Saved.ID)); shown.Steps[0].ID != "login" || !shown.Steps[1].Inputs[0].Seen {
		t.Errorf("shown = %+v", shown)
	}
	last(domain.MCPDone, `Read the automation test "Orders"`)

	// Refused, with the names the AI used; nothing changes.
	step := func(rest string) string {
		return fmt.Sprintf(`{"name":"New","steps":[{"id":"a","requestId":%d},{"id":"b",%s}]}`, ids[0].ID, rest)
	}
	for args, wants := range map[string][]string{
		`{"name":"orders","` + strings.TrimPrefix(steps(""), `"`) + `}`: {`automation test`, "orders"},
		`{"name":"New","steps":[]}`:                                     {"steps: must have 1 to 50"},
		step(`"requestId":999999`):                                      {"steps[1].requestId", "not found"},
		step(fmt.Sprintf(`"requestId":%d`, ids[3].ID)):                  {"steps[1].requestId", "WebSocket"},
		step(fmt.Sprintf(`"requestId":%d,"retries":99`, ids[1].ID)):     {"steps[1].retries"},
		step(fmt.Sprintf(`"requestId":%d,"inputs":[{"fromStep":"b","from":"status","to":"query","name":"x"}]`, ids[1].ID)):           {"steps[1].inputs[0].fromStep", "earlier step"},
		step(fmt.Sprintf(`"requestId":%d,"inputs":[{"fromStep":"a","from":"body","path":"id","to":"query","name":"x"}]`, ids[1].ID)): {"steps[1].inputs[0].path"},
		step(fmt.Sprintf(`"requestId":%d,"inputs":[{"fromStep":"a","from":"status","to":"body","name":"x"}]`, ids[2].ID)):            {"steps[1].inputs[0].name", "no JSON or form body"},
	} {
		c.refused("create_automation_test", args, wants...)
	}
	last(domain.MCPRefused, "Tried to create the automation test")
	c.refused("get_automation_test", `{"id":999999}`, "automation test not found")
	c.refused("update_automation_test", `{"id":999999,"name":"x"}`, "automation test not found")
	last(domain.MCPRefused, "Tried to change automation test 999999")

	// Another workspace, and a viewer.
	other := create[domain.Workspace](api, "bob", "/workspaces", map[string]any{"name": "B"})
	bob := connectMCP(t, api, "bob")
	bob.refused("get_automation_test", fmt.Sprintf(`{"id":%d}`, made.Saved.ID), "automation test not found")
	bob.refused("create_automation_test", fmt.Sprintf(`{"workspaceId":%d,%s`, other.ID, step(fmt.Sprintf(`"requestId":%d`, ids[1].ID))[1:]), "steps[0].requestId")
	api.do("alice", http.MethodPost, base+"/members", map[string]any{"email": "bob@example.test", "role": "viewer"}).expect(http.StatusCreated)
	bob.refused("update_automation_test", fmt.Sprintf(`{"workspaceId":%d,"id":%d,"name":"x"}`, ws.ID, made.Saved.ID), "editor")

	if flows := get[listResponse[domain.Flow]](api, "alice", base+"/flows").Items; len(flows) != 1 || flows[0].Name != "Orders" {
		t.Errorf("flows = %+v", flows)
	}
	var audit strings.Builder
	for _, e := range get[listResponse[domain.AuditEntry]](api, "alice", base+"/audit-logs?limit=100").Items {
		audit.WriteString(e.Action + " ")
	}
	if !strings.Contains(audit.String(), domain.AuditMCPFlowCreate) || !strings.Contains(audit.String(), domain.AuditMCPFlowUpdate) {
		t.Errorf("audit log = %s", audit.String())
	}
	var runs int
	if err := api.db.QueryRow("SELECT COUNT(*) FROM runs").Scan(&runs); err != nil || runs != 0 {
		t.Errorf("runs = %d, %v", runs, err)
	}

	// A request that moves to another host is pointed out.
	moved := mcpOK[struct{ Warnings []string }](c, "update_request", fmt.Sprintf(`{"id":%d,"url":"https://other.example.test/login"}`, ids[0].ID)).Warnings
	if len(moved) != 1 || !strings.Contains(moved[0], "https://other.example.test instead of https://example.test") {
		t.Errorf("moved = %q", moved)
	}
	if d := last(domain.MCPDone, "URL"); len(d.Warnings) != 1 {
		t.Errorf("logged = %+v", d)
	}
}
