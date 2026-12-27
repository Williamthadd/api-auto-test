package httpapi

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
	"github.com/williamthadd/api-auto-test/apps/api/internal/testutil"
)

// TestWorkspaceScopingIntegration: a user must never read or change another
// workspace's data, whether through their own workspace path or the victim's.
func TestWorkspaceScopingIntegration(t *testing.T) {
	t.Parallel()
	api := newTestAPI(t)
	aliceWS, wsA := api.workspace("alice", "Alice")
	_, wsM := api.workspace("mallory", "Mallory")

	// Alice's data.
	col := create[domain.Collection](api, "alice", wsA+"/collections", map[string]any{"name": "Private"})
	prof := create[domain.AuthProfile](api, "alice", wsA+"/auth-profiles", map[string]any{"name": "Prod token", "type": "bearer", "secrets": map[string]any{"token": "alice-token"}})
	req := create[domain.Request](api, "alice", wsA+"/requests", map[string]any{"collectionId": col.ID, "name": "Secret API", "url": "https://internal.example.com"})
	env := create[domain.Environment](api, "alice", wsA+"/environments", map[string]any{"name": "Prod", "variables": []map[string]any{{"key": "k", "value": "v"}}})
	lp := create[domain.LoadProfile](api, "alice", wsA+"/load-profiles", map[string]any{"name": "LP", "spec": map[string]any{"executor": "constant-vus", "vus": 1, "durationSec": 1}})
	var ds domain.Dataset
	api.upload("alice", wsA+"/datasets", map[string]string{"name": "creds"}, "c.csv", []byte("user,pass\na,b\n")).expect(http.StatusCreated).decode(&ds)
	al := create[domain.AllowlistEntry](api, "alice", wsA+"/allowlist", map[string]string{"host": "alice.example.com"})

	// Mallory's own collection, used to attempt cross-workspace references.
	mcol := create[domain.Collection](api, "mallory", wsM+"/collections", map[string]any{"name": "Mine"})

	resources := []struct {
		path string
		body any
	}{
		{fmt.Sprintf("/collections/%d", col.ID), map[string]any{"name": "pwned"}},
		{fmt.Sprintf("/requests/%d", req.ID), map[string]any{"name": "pwned", "url": "https://evil.example.com"}},
		{fmt.Sprintf("/environments/%d", env.ID), map[string]any{"name": "pwned"}},
		{fmt.Sprintf("/auth-profiles/%d", prof.ID), map[string]any{"name": "pwned", "type": "none"}},
		{fmt.Sprintf("/load-profiles/%d", lp.ID), map[string]any{"name": "pwned", "spec": map[string]any{"executor": "constant-vus", "vus": 1, "durationSec": 1}}},
		{fmt.Sprintf("/datasets/%d", ds.ID), nil},
		{fmt.Sprintf("/datasets/%d/preview", ds.ID), nil},
	}
	for _, base := range []string{wsM, wsA} { // via her own workspace, and via Alice's
		for _, r := range resources {
			path := base + r.path
			if got := api.do("mallory", http.MethodGet, path, nil).Code; got != http.StatusNotFound {
				t.Errorf("GET %s = %d, want 404", path, got)
			}
			if r.body != nil {
				if got := api.do("mallory", http.MethodPut, path, r.body).Code; got != http.StatusNotFound {
					t.Errorf("PUT %s = %d, want 404", path, got)
				}
			}
			if !strings.HasSuffix(path, "/preview") {
				if got := api.do("mallory", http.MethodDelete, path, nil).Code; got != http.StatusNotFound {
					t.Errorf("DELETE %s = %d, want 404", path, got)
				}
			}
		}
		for p, body := range map[string]any{
			fmt.Sprintf("/collections/%d/move", col.ID):      map[string]any{"parentId": mcol.ID, "position": 0},
			fmt.Sprintf("/collections/%d/duplicate", col.ID): nil,
			fmt.Sprintf("/requests/%d/move", req.ID):         map[string]any{"collectionId": mcol.ID, "position": 0},
			fmt.Sprintf("/requests/%d/duplicate", req.ID):    nil,
		} {
			if got := api.do("mallory", http.MethodPost, base+p, body).Code; got != http.StatusNotFound {
				t.Errorf("POST %s%s = %d, want 404", base, p, got)
			}
		}
		if got := api.do("mallory", http.MethodDelete, fmt.Sprintf("%s/allowlist/%d", base, al.ID), nil).Code; got != http.StatusNotFound {
			t.Errorf("DELETE allowlist via %s = %d, want 404", base, got)
		}
	}
	// Workspace-level endpoints of Alice's workspace.
	for _, p := range []string{"", "/members", "/quota", "/allowlist", "/audit-logs", "/collections", "/environments", "/auth-profiles", "/load-profiles", "/datasets"} {
		if got := api.do("mallory", http.MethodGet, wsA+p, nil).Code; got != http.StatusNotFound {
			t.Errorf("GET %s%s = %d, want 404", wsA, p, got)
		}
	}

	// Cross-workspace references are rejected.
	api.do("mallory", http.MethodPost, wsM+"/requests", map[string]any{"collectionId": col.ID, "name": "x", "url": "https://a.example.com"}).expect(http.StatusBadRequest)
	api.do("mallory", http.MethodPost, wsM+"/requests", map[string]any{"collectionId": mcol.ID, "name": "x", "url": "https://a.example.com", "authMode": "profile", "authProfileId": prof.ID}).expect(http.StatusBadRequest)
	api.do("mallory", http.MethodPost, wsM+"/collections", map[string]any{"name": "x", "parentId": col.ID}).expect(http.StatusBadRequest)
	api.do("mallory", http.MethodPost, wsM+"/collections", map[string]any{"name": "x", "authProfileId": prof.ID}).expect(http.StatusBadRequest)
	api.do("mallory", http.MethodPost, fmt.Sprintf("%s/collections/%d/move", wsM, mcol.ID), map[string]any{"parentId": col.ID}).expect(http.StatusBadRequest)

	// Mallory's listings contain nothing of Alice's.
	tree := get[domain.CollectionTree](api, "mallory", wsM+"/collections")
	if len(tree.Collections) != 1 || len(tree.Requests) != 0 {
		t.Errorf("mallory tree = %+v", tree)
	}
	for _, p := range []string{"/environments", "/auth-profiles", "/load-profiles", "/datasets", "/allowlist"} {
		var l listResponse[map[string]any]
		api.do("mallory", http.MethodGet, wsM+p, nil).expect(http.StatusOK).decode(&l)
		if len(l.Items) != 0 {
			t.Errorf("mallory %s = %v", p, l.Items)
		}
	}

	// Alice's data is untouched.
	if got := get[domain.Collection](api, "alice", fmt.Sprintf("%s/collections/%d", wsA, col.ID)); got.Name != "Private" {
		t.Errorf("collection renamed: %+v", got)
	}
	if got := get[domain.Request](api, "alice", fmt.Sprintf("%s/requests/%d", wsA, req.ID)); got.URL != "https://internal.example.com" {
		t.Errorf("request changed: %+v", got)
	}
	vals, err := api.svc.AuthProfileSecretValues(t.Context(), aliceWS, prof.ID)
	if err != nil || vals["token"] != "alice-token" {
		t.Errorf("alice secret = %v, %v", vals, err)
	}
	if got := get[listResponse[domain.Dataset]](api, "alice", wsA+"/datasets"); len(got.Items) != 1 {
		t.Errorf("alice datasets = %+v", got.Items)
	}
	// Secret lookups are scoped too: another workspace id sees nothing.
	if vals, err := api.svc.AuthProfileSecretValues(t.Context(), aliceWS+1, prof.ID); err != nil || len(vals) != 0 {
		t.Errorf("cross-workspace secret lookup = %v, %v", vals, err)
	}
}

// TestSecretsNeverReturnedIntegration: secret values appear in no API
// response, no audit entry, and no database column in plaintext, yet still
// round-trip for the run pipeline.
func TestSecretsNeverReturnedIntegration(t *testing.T) {
	t.Parallel()
	api := newTestAPI(t)
	wsID, ws := api.workspace("alice", "A")
	sentinel := "S3NT1NEL-" + testutil.RandomSuffix(t)
	s := func(n int) string { return fmt.Sprintf("%s-%d", sentinel, n) }

	env := create[domain.Environment](api, "alice", ws+"/environments", map[string]any{"name": "E", "variables": []map[string]any{
		{"key": "token", "value": s(1), "isSecret": true}, {"key": "plain", "value": "visible"},
	}})
	api.do("alice", http.MethodPut, fmt.Sprintf("%s/environments/%d", ws, env.ID), map[string]any{"name": "E", "variables": []map[string]any{
		{"key": "token", "value": s(2), "isSecret": true}, {"key": "plain", "value": "visible"}, {"key": "extra", "value": s(3), "isSecret": true},
	}}).expect(http.StatusOK)

	var profiles []domain.AuthProfile
	for i, body := range []map[string]any{
		{"type": "bearer", "secrets": map[string]any{"token": s(10)}},
		{"type": "basic", "config": map[string]any{"username": "u"}, "secrets": map[string]any{"password": s(11)}},
		{"type": "api_key", "config": map[string]any{"in": "header", "name": "X-Key"}, "secrets": map[string]any{"value": s(12)}},
		{"type": "oauth2_password", "config": map[string]any{"tokenUrl": "https://a.example.com/t", "clientId": "c", "username": "u"}, "secrets": map[string]any{"password": s(13), "clientSecret": s(14)}},
		{"type": "login_flow", "config": map[string]any{"request": map[string]any{"url": "https://a.example.com/login"}, "extract": map[string]any{"from": "header", "name": "X-Token"}, "apply": map[string]any{"as": "header", "name": "X-Token"}}, "secrets": map[string]any{"pin": s(15)}},
	} {
		body["name"] = fmt.Sprintf("p%d", i)
		profiles = append(profiles, create[domain.AuthProfile](api, "alice", ws+"/auth-profiles", body))
	}
	// Update a secret through PUT as well.
	api.do("alice", http.MethodPut, fmt.Sprintf("%s/auth-profiles/%d", ws, profiles[0].ID), map[string]any{"name": "p0", "type": "bearer", "secrets": map[string]any{"token": s(16)}}).expect(http.StatusOK)

	// Read everything back through every endpoint.
	for _, p := range []string{"/environments", fmt.Sprintf("/environments/%d", env.ID), "/auth-profiles", "/audit-logs?limit=100", "", "/members", "/collections"} {
		api.do("alice", http.MethodGet, ws+p, nil).expect(http.StatusOK)
	}
	for _, p := range profiles {
		api.do("alice", http.MethodGet, fmt.Sprintf("%s/auth-profiles/%d", ws, p.ID), nil).expect(http.StatusOK)
	}
	api.do("alice", http.MethodGet, "/me", nil).expect(http.StatusOK)

	api.mu.Lock()
	for i, b := range api.bodies {
		if strings.Contains(b, sentinel) {
			t.Errorf("response %d leaks a secret: %s", i, b)
		}
	}
	n := len(api.bodies)
	api.mu.Unlock()
	if n < 15 {
		t.Fatalf("only %d responses captured", n)
	}

	// No plaintext anywhere in the database (every text, JSON and binary column).
	rows, err := api.db.QueryContext(t.Context(), `SELECT table_name, column_name FROM information_schema.columns
		WHERE table_schema = DATABASE() AND data_type IN ('char','varchar','text','mediumtext','longtext','json','blob','mediumblob','varbinary','binary')`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	type col struct{ table, column string }
	var cols []col
	for rows.Next() {
		var c col
		if err := rows.Scan(&c.table, &c.column); err != nil {
			t.Fatal(err)
		}
		cols = append(cols, c)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, c := range cols {
		var hits int
		// Identifiers come from information_schema, not user input.
		q := fmt.Sprintf("SELECT COUNT(*) FROM `%s` WHERE CAST(`%s` AS CHAR) LIKE ?", c.table, c.column) //nolint:gosec // test-only, trusted identifiers
		if err := api.db.QueryRowContext(t.Context(), q, "%"+sentinel+"%").Scan(&hits); err != nil {
			t.Fatalf("scan %s.%s: %v", c.table, c.column, err)
		}
		if hits > 0 {
			t.Errorf("plaintext secret found in %s.%s", c.table, c.column)
		}
	}

	// Round trip for the run pipeline.
	_, envSecrets, err := api.svc.EnvironmentValues(t.Context(), wsID, env.ID)
	if err != nil || envSecrets["token"] != s(2) || envSecrets["extra"] != s(3) {
		t.Fatalf("env secrets = %v, %v", envSecrets, err)
	}
	vals, err := api.svc.AuthProfileSecretValues(t.Context(), wsID, profiles[3].ID)
	if err != nil || vals["password"] != s(13) || vals["clientSecret"] != s(14) {
		t.Fatalf("profile secrets = %v, %v", vals, err)
	}
	if vals, _ := api.svc.AuthProfileSecretValues(t.Context(), wsID, profiles[0].ID); vals["token"] != s(16) {
		t.Fatalf("updated token = %q", vals["token"])
	}
}

func TestKeyRotationIntegration(t *testing.T) {
	t.Parallel()
	api := newTestAPI(t)
	wsID, ws := api.workspace("alice", "A")
	env := create[domain.Environment](api, "alice", ws+"/environments", map[string]any{"name": "E", "variables": []map[string]any{
		{"key": "a", "value": "secret-a", "isSecret": true}, {"key": "b", "value": "secret-b", "isSecret": true},
	}})
	var ds domain.Dataset
	api.upload("alice", ws+"/datasets", nil, "d.csv", []byte("x\n1\n")).expect(http.StatusCreated).decode(&ds)
	alice := userID(api, "alice")
	if err := api.svc.SaveAIConnection(t.Context(), alice, "", domain.AIConnection{Provider: domain.AIClaude, Method: domain.AIMethodKey}, []byte("ai-key")); err != nil {
		t.Fatal(err)
	}

	k1, k2 := strings.Repeat("k", 32), strings.Repeat("n", 32)
	store := repository.NewStore(api.db)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	rotating := service.New(store, newKeyring(t, 2, map[uint16]string{1: k1, 2: k2}), domain.DefaultLimits(), logger)

	rep, err := rotating.RotateKeys(context.Background(), 1) // batch of 1 exercises paging
	if err != nil {
		t.Fatal(err)
	}
	if rep.Secrets != 2 || rep.Datasets != 1 || rep.AIConnections != 1 {
		t.Fatalf("report = %+v", rep)
	}
	if rep, _ := rotating.RotateKeys(context.Background(), 10); rep.Secrets != 0 || rep.Datasets != 0 || rep.AIConnections != 0 {
		t.Fatalf("second pass should be a no-op: %+v", rep)
	}
	counts, err := rotating.KeyVersionCounts(context.Background())
	if err != nil || len(counts) != 1 || counts[2] != 3 {
		t.Fatalf("key versions = %v, %v", counts, err)
	}

	// Old key retired: everything still decrypts with key 2 alone.
	retired := service.New(store, newKeyring(t, 2, map[uint16]string{2: k2}), domain.DefaultLimits(), logger)
	_, vals, err := retired.EnvironmentValues(context.Background(), wsID, env.ID)
	if err != nil || vals["a"] != "secret-a" || vals["b"] != "secret-b" {
		t.Fatalf("after rotation = %v, %v", vals, err)
	}
	data, err := retired.DatasetContent(context.Background(), wsID, ds.ID)
	if err != nil || string(data) != "x\n1\n" {
		t.Fatalf("dataset after rotation = %q, %v", data, err)
	}
	if key, err := retired.AICredential(t.Context(), alice, domain.AIClaude); err != nil || string(key) != "ai-key" {
		t.Fatalf("ai connection after rotation = %q, %v", key, err)
	}
	// The original keyring (key 1 only) can no longer read rotated values.
	if _, _, err := api.svc.EnvironmentValues(context.Background(), wsID, env.ID); err == nil {
		t.Fatal("old keyring should not decrypt rotated secrets")
	}
}
