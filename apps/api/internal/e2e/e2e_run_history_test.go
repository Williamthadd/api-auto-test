package e2e

import (
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

type runListPage struct {
	Items    []domain.Run `json:"items"`
	Total    int64        `json:"total"`
	Page     int          `json:"page"`
	PageSize int          `json:"pageSize"`
}

// The run history pages by number with a total, and finished runs can be deleted one at a
// time or several at once, all or nothing, while active runs are protected.
func TestRunHistoryPagingAndDelete(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	req := f.request("history", "GET", "/items", 0, nil)
	// Debug sends are runs too (kind=debug) and finish in about a second.
	for range 5 {
		e.send(f, req)
	}
	list := func(query string) runListPage {
		t.Helper()
		var p runListPage
		e.must(http.StatusOK, "alice", http.MethodGet, f.ws+"/runs?kind=debug"+query, nil, &p)
		return p
	}

	var ids []string
	for page := 1; page <= 3; page++ {
		p := list("&limit=2&page=" + strconv.Itoa(page))
		want := 2
		if page == 3 {
			want = 1
		}
		if p.Total != 5 || p.Page != page || p.PageSize != 2 || len(p.Items) != want {
			t.Fatalf("page %d = total %d page %d size %d items %d", page, p.Total, p.Page, p.PageSize, len(p.Items))
		}
		for _, r := range p.Items {
			ids = append(ids, r.ID)
		}
	}
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	slices.Reverse(sorted)
	if !slices.Equal(ids, sorted) || len(slices.Compact(sorted)) != 5 {
		t.Fatalf("pages must not overlap and must be newest first: %v", ids)
	}
	if p := list("&limit=2&page=4"); p.Total != 5 || len(p.Items) != 0 {
		t.Errorf("a page past the end = %+v", p)
	}
	if r := e.do("alice", http.MethodGet, f.ws+"/runs?page=0", nil); r.code != http.StatusBadRequest {
		t.Errorf("page 0 = %d %s", r.code, r.body)
	}

	t.Run("delete one run, then two at once", func(t *testing.T) {
		e.must(http.StatusNoContent, "alice", http.MethodDelete, f.ws+"/runs/"+ids[0], nil, nil)
		var out struct {
			Deleted int `json:"deleted"`
		}
		e.must(http.StatusOK, "alice", http.MethodPost, f.ws+"/runs/delete", map[string]any{"ids": ids[1:3]}, &out)
		if out.Deleted != 2 {
			t.Errorf("deleted = %d", out.Deleted)
		}
		if p := list("&page=1"); p.Total != 2 {
			t.Errorf("total after deleting 3 = %d", p.Total)
		}
		for _, path := range []string{"", "/metrics", "/logs"} {
			if r := e.do("alice", http.MethodGet, f.ws+"/runs/"+ids[0]+path, nil); r.code != http.StatusNotFound {
				t.Errorf("deleted run%s = %d", path, r.code)
			}
		}
	})

	t.Run("a bulk delete with an unknown id deletes nothing", func(t *testing.T) {
		r := e.do("alice", http.MethodPost, f.ws+"/runs/delete",
			map[string]any{"ids": []string{ids[3], "01ZZZZZZZZZZZZZZZZZZZZZZZZ"}})
		if r.code != http.StatusNotFound {
			t.Errorf("= %d %s", r.code, r.body)
		}
		if p := list("&page=1"); p.Total != 2 {
			t.Errorf("total = %d, nothing should have been deleted", p.Total)
		}
		if r := e.do("alice", http.MethodPost, f.ws+"/runs/delete", map[string]any{"ids": []string{}}); r.code != http.StatusBadRequest {
			t.Errorf("an empty list = %d", r.code)
		}
	})

	t.Run("an active run is protected until it is aborted", func(t *testing.T) {
		var run domain.Run
		e.must(http.StatusAccepted, "alice", http.MethodPost, f.ws+"/runs",
			map[string]any{"requestId": req, "environmentId": f.envID, "load": load(1, 60)}, &run)
		if r := e.do("alice", http.MethodDelete, f.ws+"/runs/"+run.ID, nil); r.code != http.StatusConflict {
			t.Errorf("deleting an active run = %d %s", r.code, r.body)
		}
		e.must(http.StatusAccepted, "alice", http.MethodPost, f.ws+"/runs/"+run.ID+"/abort", nil, nil)
		e.waitRun(f.ws, run.ID, 60*time.Second)
		e.must(http.StatusNoContent, "alice", http.MethodDelete, f.ws+"/runs/"+run.ID, nil, nil)
	})

	var audit struct {
		Items []domain.AuditEntry
	}
	e.must(http.StatusOK, "alice", http.MethodGet, f.ws+"/audit-logs?limit=100", nil, &audit)
	deletes := 0
	for _, a := range audit.Items {
		if a.Action == "run.delete" {
			deletes++
		}
	}
	if deletes != 3 {
		t.Errorf("run.delete audit entries = %d, want 3", deletes)
	}
}
