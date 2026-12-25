package httpapi

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

func TestAuthRequiredIntegration(t *testing.T) {
	t.Parallel()
	api := newTestAPI(t)
	for _, path := range []string{"/me", "/workspaces", "/workspaces/1/collections"} {
		if r := api.do("", http.MethodGet, path, nil); r.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without identity = %d, want 401", path, r.Code)
		}
	}
	// Health stays public.
	api.do("", http.MethodGet, "/health", nil).expect(http.StatusOK)
}

func TestWorkspacesAndMembersIntegration(t *testing.T) {
	t.Parallel()
	api := newTestAPI(t)

	var me meResponse
	api.do("alice", http.MethodGet, "/me", nil).expect(http.StatusOK).decode(&me)
	if me.User.Email != "alice@example.test" || len(me.Workspaces) != 0 {
		t.Fatalf("first /me = %+v", me)
	}

	wsID, ws := api.workspace("alice", "  Team A  ")
	w := get[domain.Workspace](api, "alice", ws)
	if w.Name != "Team A" || w.Role != domain.RoleOwner {
		t.Fatalf("workspace = %+v", w)
	}
	q := get[domain.Quota](api, "alice", ws+"/quota")
	if q.MaxVUs != 100 || q.MaxDurationSec != 600 || q.MaxConcurrentRuns != 5 || q.MaxRunsPerDay != 50 {
		t.Errorf("default quota = %+v", q)
	}
	api.do("alice", http.MethodPut, ws, map[string]string{"name": "Renamed"}).expect(http.StatusOK)
	api.do("alice", http.MethodPut, ws, map[string]string{"name": "  "}).expect(http.StatusBadRequest)

	// Bob must have signed in once before he can be added.
	api.do("alice", http.MethodPost, ws+"/members", map[string]string{"email": "bob@example.test", "role": "viewer"}).expect(http.StatusBadRequest)
	api.do("bob", http.MethodGet, "/me", nil).expect(http.StatusOK)
	api.do("bob", http.MethodGet, ws, nil).expect(http.StatusNotFound) // not a member yet
	m := create[domain.Member](api, "alice", ws+"/members", map[string]string{"email": "bob@example.test", "role": "viewer"})
	api.do("alice", http.MethodPost, ws+"/members", map[string]string{"email": "bob@example.test", "role": "viewer"}).expect(http.StatusConflict)

	// Viewer: read-only.
	api.do("bob", http.MethodGet, ws+"/collections", nil).expect(http.StatusOK)
	api.do("bob", http.MethodPost, ws+"/collections", map[string]string{"name": "x"}).expect(http.StatusForbidden)
	api.do("bob", http.MethodPut, ws, map[string]string{"name": "hijack"}).expect(http.StatusForbidden)
	api.do("bob", http.MethodGet, ws+"/audit-logs", nil).expect(http.StatusForbidden)

	// Editor: can write content, not manage members.
	api.do("alice", http.MethodPut, fmt.Sprintf("%s/members/%d", ws, m.UserID), map[string]string{"role": "editor"}).expect(http.StatusNoContent)
	api.do("alice", http.MethodPut, fmt.Sprintf("%s/members/%d", ws, m.UserID), map[string]string{"role": "editor"}).expect(http.StatusNoContent) // idempotent
	api.do("bob", http.MethodPost, ws+"/collections", map[string]string{"name": "x"}).expect(http.StatusCreated)
	api.do("bob", http.MethodPost, ws+"/members", map[string]string{"email": "alice@example.test", "role": "viewer"}).expect(http.StatusForbidden)
	api.do("alice", http.MethodPut, fmt.Sprintf("%s/members/%d", ws, m.UserID), map[string]string{"role": "god"}).expect(http.StatusBadRequest)

	// The last owner cannot leave or be demoted.
	var members listResponse[domain.Member]
	api.do("alice", http.MethodGet, ws+"/members", nil).expect(http.StatusOK).decode(&members)
	if len(members.Items) != 2 {
		t.Fatalf("members = %+v", members.Items)
	}
	aliceID := me.User.ID
	api.do("alice", http.MethodPut, fmt.Sprintf("%s/members/%d", ws, aliceID), map[string]string{"role": "editor"}).expect(http.StatusConflict)
	api.do("alice", http.MethodDelete, fmt.Sprintf("%s/members/%d", ws, aliceID), nil).expect(http.StatusConflict)

	// Members can leave; owners can remove.
	api.do("bob", http.MethodDelete, fmt.Sprintf("%s/members/%d", ws, m.UserID), nil).expect(http.StatusNoContent)
	api.do("bob", http.MethodGet, ws, nil).expect(http.StatusNotFound)
	api.do("alice", http.MethodDelete, fmt.Sprintf("%s/members/%d", ws, m.UserID), nil).expect(http.StatusNotFound)

	// Audit log records membership changes, newest first, with paging.
	var page auditPage
	api.do("alice", http.MethodGet, ws+"/audit-logs?limit=2", nil).expect(http.StatusOK).decode(&page)
	if len(page.Items) != 2 || page.NextBefore == nil || page.Items[0].Action != domain.AuditMemberRemove {
		t.Fatalf("audit page 1 = %+v", page)
	}
	var page2 auditPage
	api.do("alice", http.MethodGet, fmt.Sprintf("%s/audit-logs?limit=50&before=%d", ws, *page.NextBefore), nil).expect(http.StatusOK).decode(&page2)
	var actions []string
	for _, e := range append(page.Items, page2.Items...) {
		actions = append(actions, e.Action)
	}
	for _, want := range []string{domain.AuditWorkspaceCreate, domain.AuditMemberAdd, domain.AuditMemberUpdate, domain.AuditMemberRemove} {
		if !slices.Contains(actions, want) {
			t.Errorf("audit log missing %s: %v", want, actions)
		}
	}
	_ = wsID
}

func TestAllowlistAndAdminIntegration(t *testing.T) {
	t.Parallel()
	api := newTestAPI(t)
	wsID, ws := api.workspace("alice", "A")

	e := create[domain.AllowlistEntry](api, "alice", ws+"/allowlist", map[string]string{"host": "API.Example.COM."})
	if e.Host != "api.example.com" || e.Verified || len(e.VerifyToken) != 32 || e.VerifyMethod != "dns_txt" {
		t.Fatalf("entry = %+v", e)
	}
	api.do("alice", http.MethodPost, ws+"/allowlist", map[string]string{"host": "api.example.com"}).expect(http.StatusConflict)
	for _, bad := range []string{"https://api.example.com", "api.example.com:8443", "*.example.com", "api.example.com/path", ""} {
		api.do("alice", http.MethodPost, ws+"/allowlist", map[string]string{"host": bad}).expect(http.StatusBadRequest)
	}

	// Manual verification and quota changes are admin-only (admins need not be members).
	verifyPath := fmt.Sprintf("/admin/workspaces/%d/allowlist/%d/verify", wsID, e.ID)
	api.do("alice", http.MethodPost, verifyPath, nil).expect(http.StatusForbidden)
	var verified domain.AllowlistEntry
	api.do("admin-ops", http.MethodPost, verifyPath, nil).expect(http.StatusOK).decode(&verified)
	if !verified.Verified || verified.VerifyMethod != "manual_admin" || verified.VerifiedAt == nil {
		t.Fatalf("verified = %+v", verified)
	}
	api.do("admin-ops", http.MethodPost, fmt.Sprintf("/admin/workspaces/%d/allowlist/999999/verify", wsID), nil).expect(http.StatusNotFound)

	quotaPath := fmt.Sprintf("/admin/workspaces/%d/quota", wsID)
	newQuota := domain.Quota{MaxVUs: 500, MaxDurationSec: 3600, MaxConcurrentRuns: 2, MaxRunsPerDay: 100}
	api.do("alice", http.MethodPut, quotaPath, newQuota).expect(http.StatusForbidden)
	api.do("admin-ops", http.MethodPut, quotaPath, domain.Quota{MaxVUs: 0, MaxDurationSec: 1, MaxConcurrentRuns: 1, MaxRunsPerDay: 1}).expect(http.StatusBadRequest)
	api.do("admin-ops", http.MethodPut, quotaPath, newQuota).expect(http.StatusOK)
	newQuota.MaxFlowRunsPerDay = 500 // left out of the update, so the default stays
	if got := get[domain.Quota](api, "alice", ws+"/quota"); got != newQuota {
		t.Fatalf("quota = %+v, want %+v", got, newQuota)
	}
	api.do("admin-ops", http.MethodPut, "/admin/workspaces/999999/quota", newQuota).expect(http.StatusNotFound)

	api.do("alice", http.MethodDelete, fmt.Sprintf("%s/allowlist/%d", ws, e.ID), nil).expect(http.StatusNoContent)
	api.do("alice", http.MethodDelete, fmt.Sprintf("%s/allowlist/%d", ws, e.ID), nil).expect(http.StatusNotFound)

	var page auditPage
	api.do("alice", http.MethodGet, ws+"/audit-logs", nil).expect(http.StatusOK).decode(&page)
	var actions []string
	for _, a := range page.Items {
		actions = append(actions, a.Action)
	}
	for _, want := range []string{domain.AuditAllowlistAdd, domain.AuditAllowlistVerify, domain.AuditQuotaUpdate, domain.AuditAllowlistRemove} {
		if !slices.Contains(actions, want) {
			t.Errorf("audit log missing %s: %v", want, actions)
		}
	}
}
