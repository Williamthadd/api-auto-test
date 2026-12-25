package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

func TestCollectionsAndRequestsIntegration(t *testing.T) {
	t.Parallel()
	api := newTestAPI(t)
	_, ws := api.workspace("alice", "A")

	apiCol := create[domain.Collection](api, "alice", ws+"/collections", map[string]any{"name": "API", "hooksScript": "export function setup() {}"})
	users := create[domain.Collection](api, "alice", ws+"/collections", map[string]any{"name": "Users", "parentId": apiCol.ID})
	other := create[domain.Collection](api, "alice", ws+"/collections", map[string]any{"name": "Other"})
	if users.ParentID == nil || *users.ParentID != apiCol.ID || apiCol.HooksScript == nil {
		t.Fatalf("collections = %+v / %+v", apiCol, users)
	}
	api.do("alice", http.MethodPost, ws+"/collections", map[string]any{"name": "Orphan", "parentId": 999999}).expect(http.StatusBadRequest)
	api.do("alice", http.MethodPost, ws+"/collections", map[string]any{"name": ""}).expect(http.StatusBadRequest)
	api.do("alice", http.MethodPost, ws+"/collections", map[string]any{"name": "x", "bogus": 1}).expect(http.StatusBadRequest)

	profile := create[domain.AuthProfile](api, "alice", ws+"/auth-profiles", map[string]any{
		"name": "Bearer", "type": "bearer", "config": map[string]any{}, "secrets": map[string]any{"token": "t0k3n"},
	})

	t.Run("REST request round trip", func(t *testing.T) {
		r := create[domain.Request](api, "alice", ws+"/requests", map[string]any{
			"collectionId": users.ID, "name": " List users ", "method": "post",
			"url":         "https://api.example.com/users",
			"queryParams": []map[string]any{{"key": "page", "value": "{{page}}", "enabled": true}},
			"headers":     []map[string]any{{"key": "X-Trace", "value": "{{$uuid}}", "enabled": true}, {"key": "", "value": "", "enabled": false}},
			"cookies":     []map[string]any{{"key": "session", "value": "abc", "enabled": true}},
			"bodyType":    "json", "body": `{"name":"{{name}}"}`,
			"checks": []map[string]any{
				{"type": "status_in", "statuses": []int{200, 201}},
				{"type": "jsonpath_equals", "path": "$.data[0].id", "equals": 1},
				{"type": "response_time_lt", "maxMs": 800},
			},
			"settings":              map[string]any{"timeoutMs": 5000},
			"insecureSkipTlsVerify": true,
			"authMode":              "profile", "authProfileId": profile.ID,
		})
		if r.Name != "List users" || r.Method != "POST" || r.Protocol != domain.ProtocolREST || r.CollectionID != users.ID {
			t.Fatalf("request = %+v", r)
		}
		if r.Settings.TimeoutMs != 5000 || !r.Settings.FollowRedirects || r.Settings.MaxRedirects != 10 {
			t.Errorf("settings defaults not applied: %+v", r.Settings)
		}
		if len(r.Headers) != 2 || len(r.Checks) != 3 || r.Body == nil || !r.InsecureSkipTLS || *r.AuthProfileID != profile.ID {
			t.Errorf("fields lost: %+v", r)
		}
		got := get[domain.Request](api, "alice", fmt.Sprintf("%s/requests/%d", ws, r.ID))
		gotJSON, _ := json.Marshal(got.RequestSpec)
		wantJSON, _ := json.Marshal(r.RequestSpec)
		if string(gotJSON) != string(wantJSON) {
			t.Errorf("GET differs from create:\n got %s\nwant %s", gotJSON, wantJSON)
		}

		// Full replace: switch to a form body, drop auth.
		var upd domain.Request
		api.do("alice", http.MethodPut, fmt.Sprintf("%s/requests/%d", ws, r.ID), map[string]any{
			"name": "List users", "method": "PUT", "url": "{{baseUrl}}/users", "bodyType": "multipart",
			"form": []map[string]any{
				{"key": "note", "value": "hi", "enabled": true, "type": "text"},
				{"key": "avatar", "enabled": true, "type": "file", "fileName": "a.png", "contentType": "image/png", "contentBase64": "iVBORw0KGgo="},
			},
			"authMode": "none", "authProfileId": profile.ID,
		}).expect(http.StatusOK).decode(&upd)
		if upd.Method != "PUT" || upd.Body != nil || len(upd.Form) != 2 || upd.AuthProfileID != nil || upd.AuthMode != domain.AuthModeNone {
			t.Errorf("update = %+v", upd)
		}
	})

	t.Run("file script", func(t *testing.T) {
		script := map[string]any{"language": "python", "source": "def transform(rows, ctx):\n    return []\n"}
		r := create[domain.Request](api, "alice", ws+"/requests", map[string]any{
			"collectionId": other.ID, "name": "Import schedules", "method": "PUT", "url": "https://api.example.com/schedules", "fileScript": script,
		})
		path := fmt.Sprintf("%s/requests/%d", ws, r.ID)
		if got := get[domain.Request](api, "alice", path); got.FileScript == nil || got.FileScript.Language != domain.FileScriptPython || got.FileScript.Source != script["source"] {
			t.Fatalf("file script after create = %+v", got.FileScript)
		}
		if dup := create[domain.Request](api, "alice", path+"/duplicate", nil); dup.FileScript == nil || *dup.FileScript != *r.FileScript {
			t.Errorf("file script of the copy = %+v", dup.FileScript)
		}
		// PUT replaces the whole request, so leaving the script out removes it.
		var upd domain.Request
		api.do("alice", http.MethodPut, path, map[string]any{"name": "Import schedules", "method": "PUT", "url": "https://api.example.com/schedules"}).expect(http.StatusOK).decode(&upd)
		if got := get[domain.Request](api, "alice", path); upd.FileScript != nil || got.FileScript != nil {
			t.Errorf("file script after a replace without it = %+v / %+v", upd.FileScript, got.FileScript)
		}
		bad := api.do("alice", http.MethodPost, ws+"/requests", map[string]any{
			"collectionId": other.ID, "name": "x", "method": "POST", "url": "https://api.example.com", "fileScript": map[string]any{"language": "bash", "source": "ls"},
		}).expect(http.StatusBadRequest)
		if !slices.Contains(bad.fieldNames(), "fileScript.language") {
			t.Errorf("fields = %v", bad.fieldNames())
		}
	})

	t.Run("GraphQL and WebSocket requests", func(t *testing.T) {
		g := create[domain.Request](api, "alice", ws+"/requests", map[string]any{
			"collectionId": users.ID, "protocol": "graphql", "name": "Me", "method": "DELETE",
			"url":     "https://api.example.com/graphql",
			"graphql": map[string]any{"query": "query Me { me { id } }", "variables": `{"x":1}`, "operationName": "Me"},
			"checks":  []map[string]any{{"type": "graphql_no_errors"}},
		})
		if g.Method != "POST" || g.GraphQL == nil || g.GraphQL.OperationName != "Me" || g.BodyType != domain.BodyNone {
			t.Fatalf("graphql = %+v", g)
		}
		w := create[domain.Request](api, "alice", ws+"/requests", map[string]any{
			"collectionId": users.ID, "protocol": "websocket", "name": "Echo", "url": "wss://echo.example.com/ws",
			"ws": map[string]any{
				"subprotocols": []string{"graphql-transport-ws"}, "sessionMode": "steps",
				"steps": []map[string]any{
					{"type": "send", "payloadType": "json", "payload": `{"hi":1}`},
					{"type": "expect", "timeoutMs": 1000, "match": map[string]any{"type": "jsonpath_equals", "path": "$.hi", "equals": 1}},
					{"type": "close"},
				},
			},
		})
		if w.WS == nil || len(w.WS.Steps) != 3 || w.Method != "GET" {
			t.Fatalf("ws = %+v", w)
		}
		api.do("alice", http.MethodPost, ws+"/requests", map[string]any{
			"collectionId": users.ID, "protocol": "websocket", "name": "Bad", "url": "https://x.example.com",
			"ws": map[string]any{"sessionMode": "steps", "steps": []map[string]any{{"type": "teleport"}}},
		}).expect(http.StatusBadRequest)
	})

	t.Run("request validation", func(t *testing.T) {
		r := api.do("alice", http.MethodPost, ws+"/requests", map[string]any{
			"collectionId": users.ID, "name": "", "method": "FETCH", "url": "ftp://example.com",
			"headers": []map[string]any{{"key": "Bad Header", "value": "x", "enabled": true}, {"key": "X", "value": "a\r\nInjected: 1", "enabled": true}},
			"checks":  []map[string]any{{"type": "jsonpath_equals", "path": "data.id", "equals": 1}},
		}).expect(http.StatusBadRequest)
		fields := r.fieldNames()
		for _, want := range []string{"name", "method", "url", "headers[0].key", "headers[1]", "checks[0].path"} {
			if !slices.Contains(fields, want) {
				t.Errorf("missing field error %q in %v", want, fields)
			}
		}
		api.do("alice", http.MethodPost, ws+"/requests", map[string]any{"collectionId": 999999, "name": "x", "url": "https://a.example.com"}).expect(http.StatusBadRequest)
		api.do("alice", http.MethodPost, ws+"/requests", map[string]any{"collectionId": users.ID, "name": "x", "url": "https://a.example.com", "authMode": "profile", "authProfileId": 999999}).expect(http.StatusBadRequest)
		api.do("alice", http.MethodPost, ws+"/requests", `{"collectionId": 1, "name": `).expect(http.StatusBadRequest)
		r = api.do("alice", http.MethodPost, ws+"/requests", map[string]any{"collectionId": users.ID, "name": "x", "url": "https://a.example.com", "hooksScript": strings.Repeat("x", 300<<10)})
		r.expect(http.StatusBadRequest)
	})

	t.Run("tree, move, duplicate, delete", func(t *testing.T) {
		tree := get[domain.CollectionTree](api, "alice", ws+"/collections")
		if len(tree.Collections) != 3 {
			t.Fatalf("tree = %+v", tree.Collections)
		}
		// Cycle: API cannot move under its own child.
		api.do("alice", http.MethodPost, fmt.Sprintf("%s/collections/%d/move", ws, apiCol.ID), map[string]any{"parentId": users.ID, "position": 0}).expect(http.StatusBadRequest)
		api.do("alice", http.MethodPost, fmt.Sprintf("%s/collections/%d/move", ws, apiCol.ID), map[string]any{"parentId": apiCol.ID}).expect(http.StatusBadRequest)
		// Move "Other" to the front of the roots.
		api.do("alice", http.MethodPost, fmt.Sprintf("%s/collections/%d/move", ws, other.ID), map[string]any{"parentId": nil, "position": 0}).expect(http.StatusOK)
		tree = get[domain.CollectionTree](api, "alice", ws+"/collections")
		var roots []string
		for _, c := range tree.Collections {
			if c.ParentID == nil {
				roots = append(roots, c.Name)
			}
		}
		if strings.Join(roots, ",") != "Other,API" {
			t.Errorf("root order = %v", roots)
		}

		// Reorder requests inside Users: last one to the top.
		var inUsers []domain.RequestSummary
		for _, r := range tree.Requests {
			if r.CollectionID == users.ID {
				inUsers = append(inUsers, r)
			}
		}
		last := inUsers[len(inUsers)-1]
		api.do("alice", http.MethodPost, fmt.Sprintf("%s/requests/%d/move", ws, last.ID), map[string]any{"collectionId": users.ID, "position": 0}).expect(http.StatusOK)
		tree = get[domain.CollectionTree](api, "alice", ws+"/collections")
		for _, r := range tree.Requests {
			if r.CollectionID == users.ID {
				if r.ID != last.ID {
					t.Errorf("first request in Users = %d, want %d", r.ID, last.ID)
				}
				break
			}
		}

		// Duplicate a request: copy lands right after the original.
		dup := create[domain.Request](api, "alice", fmt.Sprintf("%s/requests/%d/duplicate", ws, last.ID), nil)
		if dup.Name != last.Name+" (copy)" || dup.SortOrder != 1 {
			t.Errorf("duplicate = %+v", dup)
		}

		// Deep-duplicate API (with Users and its requests).
		cp := create[domain.Collection](api, "alice", fmt.Sprintf("%s/collections/%d/duplicate", ws, apiCol.ID), nil)
		tree = get[domain.CollectionTree](api, "alice", ws+"/collections")
		var copiedChild *domain.Collection
		for i, c := range tree.Collections {
			if c.ParentID != nil && *c.ParentID == cp.ID {
				copiedChild = &tree.Collections[i]
			}
		}
		if cp.Name != "API (copy)" || copiedChild == nil || copiedChild.Name != "Users" {
			t.Fatalf("deep copy = %+v / child %+v", cp, copiedChild)
		}
		var orig, copied int
		for _, r := range tree.Requests {
			switch r.CollectionID {
			case users.ID:
				orig++
			case copiedChild.ID:
				copied++
			}
		}
		if orig == 0 || orig != copied {
			t.Errorf("requests copied = %d, want %d", copied, orig)
		}

		// Deleting a collection cascades to children and requests.
		api.do("alice", http.MethodDelete, fmt.Sprintf("%s/collections/%d", ws, cp.ID), nil).expect(http.StatusNoContent)
		api.do("alice", http.MethodGet, fmt.Sprintf("%s/collections/%d", ws, copiedChild.ID), nil).expect(http.StatusNotFound)
		api.do("alice", http.MethodDelete, fmt.Sprintf("%s/requests/%d", ws, dup.ID), nil).expect(http.StatusNoContent)
		api.do("alice", http.MethodGet, fmt.Sprintf("%s/requests/%d", ws, dup.ID), nil).expect(http.StatusNotFound)

		// Update keeps the collection's place.
		var upd domain.Collection
		api.do("alice", http.MethodPut, fmt.Sprintf("%s/collections/%d", ws, apiCol.ID), map[string]any{"name": "API v2", "authProfileId": profile.ID}).expect(http.StatusOK).decode(&upd)
		if upd.Name != "API v2" || upd.AuthProfileID == nil || upd.HooksScript != nil {
			t.Errorf("collection update = %+v", upd)
		}
		api.do("alice", http.MethodPut, fmt.Sprintf("%s/collections/%d", ws, apiCol.ID), map[string]any{"name": "API v2", "authProfileId": profile.ID}).expect(http.StatusOK)
	})

	t.Run("auth profile in use cannot be deleted", func(t *testing.T) {
		r := api.do("alice", http.MethodDelete, fmt.Sprintf("%s/auth-profiles/%d", ws, profile.ID), nil).expect(http.StatusConflict)
		if !strings.Contains(r.errorBody().Message, "used by") {
			t.Errorf("message = %q", r.errorBody().Message)
		}
	})
}

func TestEnvironmentsIntegration(t *testing.T) {
	t.Parallel()
	api := newTestAPI(t)
	wsID, ws := api.workspace("alice", "A")

	env := create[domain.Environment](api, "alice", ws+"/environments", map[string]any{
		"name": "Staging",
		"variables": []map[string]any{
			{"key": "baseUrl", "value": "https://staging.example.com", "isSecret": false},
			{"key": "apiToken", "value": "tok-1", "isSecret": true},
			{"key": "empty", "value": "", "isSecret": false},
		},
	})
	byKey := func(e domain.Environment) map[string]domain.Variable {
		m := map[string]domain.Variable{}
		for _, v := range e.Variables {
			m[v.Key] = v
		}
		return m
	}
	vars := byKey(env)
	if v := vars["apiToken"]; !v.IsSecret || !v.HasValue || v.Value != nil {
		t.Fatalf("secret variable exposed or missing: %+v", v)
	}
	if v := vars["empty"]; v.Value == nil || *v.Value != "" {
		t.Errorf("empty value lost: %+v", v)
	}
	api.do("alice", http.MethodPost, ws+"/environments", map[string]any{"name": "Staging"}).expect(http.StatusConflict)

	path := fmt.Sprintf("%s/environments/%d", ws, env.ID)
	// Keep the secret (no value), change baseUrl, add a new secret, drop "empty".
	upd := api.do("alice", http.MethodPut, path, map[string]any{
		"name": "Staging",
		"variables": []map[string]any{
			{"key": "baseUrl", "value": "https://new.example.com", "isSecret": false},
			{"key": "apiToken", "isSecret": true},
			{"key": "dbPass", "value": "pw-1", "isSecret": true},
		},
	}).expect(http.StatusOK)
	var e2 domain.Environment
	upd.decode(&e2)
	vars = byKey(e2)
	if len(vars) != 3 || !vars["apiToken"].HasValue || *vars["baseUrl"].Value != "https://new.example.com" {
		t.Fatalf("after update: %+v", e2.Variables)
	}
	plain, secretVals, err := api.svc.EnvironmentValues(t.Context(), wsID, env.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plain["baseUrl"] != "https://new.example.com" || secretVals["apiToken"] != "tok-1" || secretVals["dbPass"] != "pw-1" {
		t.Fatalf("decrypted values = %v / %v", plain, secretVals)
	}

	// A new secret needs a value; secrets are capped at MaxSecretValueBytes.
	r := api.do("alice", http.MethodPut, path, map[string]any{"name": "Staging", "variables": []map[string]any{{"key": "fresh", "isSecret": true}}})
	r.expect(http.StatusBadRequest)
	api.do("alice", http.MethodPut, path, map[string]any{"name": "Staging", "variables": []map[string]any{{"key": "big", "isSecret": true, "value": strings.Repeat("x", domain.MaxSecretValueBytes+1)}}}).expect(http.StatusBadRequest)
	api.do("alice", http.MethodPut, path, map[string]any{"name": "Staging", "variables": []map[string]any{{"key": "$uuid", "value": "x"}, {"key": "a", "value": "1"}, {"key": "a", "value": "2"}}}).expect(http.StatusBadRequest)

	// Converting a secret to plain deletes the stored secret; replacing a value rotates it.
	api.do("alice", http.MethodPut, path, map[string]any{
		"name": "Staging v2",
		"variables": []map[string]any{
			{"key": "apiToken", "value": "now-plain", "isSecret": false},
			{"key": "dbPass", "value": "pw-2", "isSecret": true},
		},
	}).expect(http.StatusOK)
	plain, secretVals, err = api.svc.EnvironmentValues(t.Context(), wsID, env.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plain["apiToken"] != "now-plain" || secretVals["dbPass"] != "pw-2" || len(secretVals) != 1 {
		t.Fatalf("after conversion = %v / %v", plain, secretVals)
	}
	var secretRows int
	if err := api.db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM secrets WHERE workspace_id = ?", wsID).Scan(&secretRows); err != nil {
		t.Fatal(err)
	}
	if secretRows != 1 {
		t.Errorf("secret rows = %d, want 1 (orphans left behind)", secretRows)
	}

	list := get[listResponse[domain.Environment]](api, "alice", ws+"/environments")
	if len(list.Items) != 1 || list.Items[0].Name != "Staging v2" {
		t.Fatalf("list = %+v", list.Items)
	}

	api.do("alice", http.MethodDelete, path, nil).expect(http.StatusNoContent)
	api.do("alice", http.MethodGet, path, nil).expect(http.StatusNotFound)
	if err := api.db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM secrets WHERE workspace_id = ?", wsID).Scan(&secretRows); err != nil {
		t.Fatal(err)
	}
	if secretRows != 0 {
		t.Errorf("secret rows after delete = %d, want 0", secretRows)
	}

	var page auditPage
	api.do("alice", http.MethodGet, ws+"/audit-logs?limit=100", nil).expect(http.StatusOK).decode(&page)
	counts := map[string]int{}
	for _, e := range page.Items {
		counts[e.Action]++
	}
	if counts[domain.AuditSecretCreate] != 2 || counts[domain.AuditSecretUpdate] != 1 || counts[domain.AuditSecretDelete] < 2 {
		t.Errorf("secret audit counts = %v", counts)
	}
}

func TestAuthProfilesIntegration(t *testing.T) {
	t.Parallel()
	api := newTestAPI(t)
	wsID, ws := api.workspace("alice", "A")

	cases := []struct {
		typ     string
		config  map[string]any
		secrets map[string]any
		check   func(t *testing.T, p domain.AuthProfile)
	}{
		{"none", map[string]any{}, nil, nil},
		{"bearer", map[string]any{"prefix": "Token"}, map[string]any{"token": "b-1"}, func(t *testing.T, p domain.AuthProfile) {
			var c domain.BearerConfig
			_ = json.Unmarshal(p.Config, &c)
			if c.Prefix != "Token" || c.HeaderName != "Authorization" {
				t.Errorf("bearer config = %+v", c)
			}
		}},
		{"basic", map[string]any{"username": "u"}, map[string]any{"password": "p"}, nil},
		{"digest", map[string]any{"username": "u"}, map[string]any{"password": "p"}, nil},
		{"api_key", map[string]any{"in": "query", "name": "api_key"}, map[string]any{"value": "k"}, nil},
		{"oauth2_client_credentials", map[string]any{"tokenUrl": "https://auth.example.com/token", "clientId": "c", "scope": "read"}, map[string]any{"clientSecret": "s"}, nil},
		{"oauth2_password", map[string]any{"tokenUrl": "{{authUrl}}/token", "clientId": "c", "username": "{{$data.user}}", "clientAuth": "basic"}, map[string]any{"password": "p", "clientSecret": "s"}, nil},
		{"login_flow", map[string]any{
			"request": map[string]any{"url": "https://api.example.com/login", "bodyType": "json", "body": `{"u":"{{$data.email}}","p":"{{$auth.password}}"}`},
			"extract": map[string]any{"from": "json", "path": "$.token"},
			"apply":   map[string]any{"as": "bearer"},
			"scope":   "per-vu",
		}, map[string]any{"password": "p"}, func(t *testing.T, p domain.AuthProfile) {
			var c domain.LoginFlowConfig
			_ = json.Unmarshal(p.Config, &c)
			if c.Request.Method != "POST" || c.Apply.Prefix != "Bearer" || c.Scope != "per-vu" {
				t.Errorf("login_flow config = %+v", c)
			}
		}},
		{"cookie_session", map[string]any{"login": map[string]any{"url": "https://api.example.com/session", "bodyType": "form_urlencoded", "body": "u=a"}}, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.typ, func(t *testing.T) {
			p := create[domain.AuthProfile](api, "alice", ws+"/auth-profiles", map[string]any{"name": "p-" + tc.typ, "type": tc.typ, "config": tc.config, "secrets": tc.secrets})
			if string(p.Type) != tc.typ || len(p.Secrets) != len(tc.secrets) {
				t.Fatalf("profile = %+v", p)
			}
			for k := range tc.secrets {
				if !p.Secrets[k].HasValue {
					t.Errorf("secret %s not reported", k)
				}
			}
			if tc.check != nil {
				tc.check(t, p)
			}
			vals, err := api.svc.AuthProfileSecretValues(t.Context(), wsID, p.ID)
			if err != nil || len(vals) != len(tc.secrets) {
				t.Fatalf("secret values = %v, %v", vals, err)
			}
			for k, v := range tc.secrets {
				if vals[k] != v {
					t.Errorf("secret %s = %q, want %q", k, vals[k], v)
				}
			}
		})
	}

	t.Run("validation", func(t *testing.T) {
		for _, body := range []map[string]any{
			{"name": "x", "type": "kerberos"},
			{"name": "x", "type": "bearer", "config": map[string]any{}},                                                    // token required
			{"name": "x", "type": "bearer", "config": map[string]any{"bogus": 1}, "secrets": map[string]any{"token": "t"}}, // unknown config field
			{"name": "x", "type": "bearer", "secrets": map[string]any{"token": "t", "password": "p"}},                      // secret not allowed
			{"name": "x", "type": "api_key", "config": map[string]any{"in": "cookie", "name": "k"}, "secrets": map[string]any{"value": "v"}},
			{"name": "x", "type": "oauth2_client_credentials", "config": map[string]any{"tokenUrl": "not a url", "clientId": "c"}, "secrets": map[string]any{"clientSecret": "s"}},
			{"name": "x", "type": "login_flow", "config": map[string]any{"request": map[string]any{"url": "https://a.example.com"}, "extract": map[string]any{"from": "json", "path": "token"}, "apply": map[string]any{"as": "bearer"}}},
		} {
			api.do("alice", http.MethodPost, ws+"/auth-profiles", body).expect(http.StatusBadRequest)
		}
		api.do("alice", http.MethodPost, ws+"/auth-profiles", map[string]any{"name": "p-none", "type": "none"}).expect(http.StatusConflict)
	})

	t.Run("update keeps, replaces, deletes and drops secrets", func(t *testing.T) {
		p := create[domain.AuthProfile](api, "alice", ws+"/auth-profiles", map[string]any{"name": "rot", "type": "oauth2_password",
			"config": map[string]any{"tokenUrl": "https://a.example.com/t", "clientId": "c", "username": "u"}, "secrets": map[string]any{"password": "p1", "clientSecret": "s1"}})
		path := fmt.Sprintf("%s/auth-profiles/%d", ws, p.ID)
		cfg := map[string]any{"tokenUrl": "https://a.example.com/t", "clientId": "c", "username": "u"}

		// Absent = keep; null = delete; string = replace.
		var upd domain.AuthProfile
		api.do("alice", http.MethodPut, path, map[string]any{"name": "rot", "type": "oauth2_password", "config": cfg,
			"secrets": map[string]any{"password": "p2", "clientSecret": nil}}).expect(http.StatusOK).decode(&upd)
		if !upd.Secrets["password"].HasValue || upd.Secrets["clientSecret"].HasValue {
			t.Fatalf("secrets = %+v", upd.Secrets)
		}
		vals, _ := api.svc.AuthProfileSecretValues(t.Context(), wsID, p.ID)
		if vals["password"] != "p2" || len(vals) != 1 {
			t.Fatalf("values = %v", vals)
		}
		// Required secrets cannot be deleted.
		api.do("alice", http.MethodPut, path, map[string]any{"name": "rot", "type": "oauth2_password", "config": cfg, "secrets": map[string]any{"password": nil}}).expect(http.StatusBadRequest)

		// Changing type drops secrets the new type does not know; its own required secret must be supplied.
		api.do("alice", http.MethodPut, path, map[string]any{"name": "rot", "type": "bearer", "config": map[string]any{}}).expect(http.StatusBadRequest)
		var changed domain.AuthProfile // fresh value: Unmarshal merges into existing maps
		api.do("alice", http.MethodPut, path, map[string]any{"name": "rot", "type": "bearer", "config": map[string]any{}, "secrets": map[string]any{"token": "t"}}).expect(http.StatusOK).decode(&changed)
		if len(changed.Secrets) != 1 || !changed.Secrets["token"].HasValue {
			t.Fatalf("after type change: %+v", changed.Secrets)
		}
		var n int
		if err := api.db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM auth_profile_secrets WHERE auth_profile_id = ?", p.ID).Scan(&n); err != nil || n != 1 {
			t.Fatalf("linked secrets = %d, %v", n, err)
		}

		api.do("alice", http.MethodDelete, path, nil).expect(http.StatusNoContent)
		api.do("alice", http.MethodGet, path, nil).expect(http.StatusNotFound)
	})

	list := get[listResponse[domain.AuthProfile]](api, "alice", ws+"/auth-profiles")
	if len(list.Items) != len(cases) {
		t.Errorf("list has %d profiles, want %d", len(list.Items), len(cases))
	}
}

func TestLoadProfilesIntegration(t *testing.T) {
	t.Parallel()
	api := newTestAPI(t)
	_, ws := api.workspace("alice", "A")

	p := create[domain.LoadProfile](api, "alice", ws+"/load-profiles", map[string]any{
		"name": "Ramp", "kind": "load",
		"spec": map[string]any{
			"executor": "ramping-vus", "startVus": 0, "vus": 999, // vus is irrelevant for ramping-vus and dropped
			"stages":    []map[string]any{{"durationSec": 30, "target": 20}, {"durationSec": 60, "target": 50}},
			"thinkTime": map[string]any{"minMs": 100, "maxMs": 500},
		},
		"thresholds": []map[string]any{{"metric": "http_req_duration", "stat": "p(95)", "op": "<", "value": 500, "abortOnFail": true}},
	})
	if p.Spec.VUs != 0 || p.Spec.PeakVUs() != 50 || p.Spec.TotalDurationSec() != 90 || len(p.Thresholds) != 1 {
		t.Fatalf("profile = %+v", p)
	}
	if expr := p.Thresholds[0].Expression(); expr != "p(95)<500" {
		t.Errorf("expression = %q", expr)
	}

	r := api.do("alice", http.MethodPost, ws+"/load-profiles", map[string]any{
		"name": "Bad",
		"spec": map[string]any{"executor": "constant-vus", "vus": 0, "durationSec": 0},
		"thresholds": []map[string]any{
			{"metric": "http_req_failed", "stat": "p(95)", "op": "<", "value": 0.01},
			{"metric": "rm -rf", "stat": "avg", "op": "<", "value": 1},
			{"metric": "http_reqs", "stat": "count", "op": "==", "value": 1},
		},
	}).expect(http.StatusBadRequest)
	fields := r.fieldNames()
	for _, want := range []string{"spec.vus", "spec.durationSec", "thresholds[0].stat", "thresholds[1].metric", "thresholds[2].op"} {
		if !slices.Contains(fields, want) {
			t.Errorf("missing %q in %v", want, fields)
		}
	}
	api.do("alice", http.MethodPost, ws+"/load-profiles", map[string]any{"name": "Raw k6", "spec": map[string]any{"executor": "constant-vus", "vus": 1, "durationSec": 1, "hosts": map[string]string{"a": "127.0.0.1"}}}).expect(http.StatusBadRequest)

	path := fmt.Sprintf("%s/load-profiles/%d", ws, p.ID)
	var upd domain.LoadProfile
	api.do("alice", http.MethodPut, path, map[string]any{
		"name": "Steady", "kind": "soak",
		"spec": map[string]any{"executor": "constant-arrival-rate", "rate": 100, "durationSec": 3600, "preAllocatedVus": 10, "maxVus": 50},
	}).expect(http.StatusOK).decode(&upd)
	if upd.Kind != domain.KindSoak || upd.Spec.TimeUnitSec != 1 || upd.Spec.PeakVUs() != 50 || len(upd.Thresholds) != 0 {
		t.Fatalf("update = %+v", upd)
	}
	if list := get[listResponse[domain.LoadProfile]](api, "alice", ws+"/load-profiles"); len(list.Items) != 1 {
		t.Fatalf("list = %+v", list.Items)
	}
	api.do("alice", http.MethodDelete, path, nil).expect(http.StatusNoContent)
	api.do("alice", http.MethodDelete, path, nil).expect(http.StatusNotFound)
}

func TestDatasetsIntegration(t *testing.T) {
	t.Parallel()
	api := newTestAPI(t)
	_, ws := api.workspace("alice", "A")

	csv := []byte("\xEF\xBB\xBFemail,password\nu1@example.test,pw1\nu2@example.test,\"pw,2\"\n")
	var ds domain.Dataset
	api.upload("alice", ws+"/datasets", map[string]string{"name": "users"}, "users.csv", csv).expect(http.StatusCreated).decode(&ds)
	if ds.Format != domain.DatasetCSV || ds.RowCount != 2 || strings.Join(ds.Columns, ",") != "email,password" || len(ds.SHA256) != 64 {
		t.Fatalf("dataset = %+v", ds)
	}
	preview := get[domain.DatasetPreview](api, "alice", fmt.Sprintf("%s/datasets/%d/preview?limit=1", ws, ds.ID))
	if len(preview.Rows) != 1 || preview.TotalRows != 2 || preview.Rows[0]["email"] != "u1@example.test" {
		t.Fatalf("preview = %+v", preview)
	}

	var js domain.Dataset
	api.upload("alice", ws+"/datasets", nil, "items.json", []byte(`[{"id":1,"name":"a"},{"id":2,"tag":"x"}]`)).expect(http.StatusCreated).decode(&js)
	if js.Name != "items.json" || js.Format != domain.DatasetJSON || strings.Join(js.Columns, ",") != "id,name,tag" {
		t.Fatalf("json dataset = %+v", js)
	}

	api.upload("alice", ws+"/datasets", map[string]string{"name": "users"}, "u.csv", csv).expect(http.StatusConflict)
	for name, content := range map[string][]byte{
		"bad-header.csv":  []byte("bad col,x\n1,2\n"),
		"ragged.csv":      []byte("a,b\n1\n"),
		"header-only.csv": []byte("a,b\n"),
		"not-array.json":  []byte(`{"a":1}`),
		"too-big.csv":     append([]byte("a\n"), []byte(strings.Repeat("x\n", testDatasetLimit))...),
	} {
		if r := api.upload("alice", ws+"/datasets", nil, name, content); r.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400 (%s)", name, r.Code, r.Body)
		}
	}
	api.upload("alice", ws+"/datasets", map[string]string{"name": "nofile"}, "", nil).expect(http.StatusBadRequest)
	api.do("alice", http.MethodPost, ws+"/datasets", map[string]any{"name": "json"}).expect(http.StatusUnsupportedMediaType)

	// Content is encrypted at rest.
	var ct []byte
	if err := api.db.QueryRowContext(t.Context(), "SELECT ciphertext FROM dataset_contents WHERE dataset_id = ?", ds.ID).Scan(&ct); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ct), "u1@example.test") {
		t.Fatal("dataset content stored in plaintext")
	}

	if list := get[listResponse[domain.Dataset]](api, "alice", ws+"/datasets"); len(list.Items) != 2 {
		t.Fatalf("list = %+v", list.Items)
	}
	api.do("alice", http.MethodDelete, fmt.Sprintf("%s/datasets/%d", ws, ds.ID), nil).expect(http.StatusNoContent)
	api.do("alice", http.MethodGet, fmt.Sprintf("%s/datasets/%d/preview", ws, ds.ID), nil).expect(http.StatusNotFound)
}
