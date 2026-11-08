package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// Several load tests of one workspace run at the same time under the default quota, each with
// its own results, and the concurrency quota still refuses a run above the limit.
func TestConcurrentLoadRuns(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()
	const runs = 3

	ids := make([]string, 0, runs)
	for i := range runs {
		req := f.request(fmt.Sprintf("concurrent-%d", i), "GET", "/items", 0, nil)
		var run domain.Run
		e.must(http.StatusAccepted, "alice", http.MethodPost, f.ws+"/runs",
			map[string]any{"requestId": req, "environmentId": f.envID, "load": load(1, 5, allOK)}, &run)
		ids = append(ids, run.ID)
	}

	// While those are active, a limit equal to their number leaves no room for another.
	e.must(http.StatusOK, "admin", http.MethodPut, fmt.Sprintf("/admin/workspaces/%d/quota", f.wsID),
		map[string]any{"maxVus": 100, "maxDurationSec": 600, "maxConcurrentRuns": runs, "maxRunsPerDay": 50}, nil)
	extra := f.request("concurrent-extra", "GET", "/items", 0, nil)
	refused := e.do("alice", http.MethodPost, f.ws+"/runs",
		map[string]any{"requestId": extra, "environmentId": f.envID, "load": load(1, 5, allOK)})
	if refused.code == http.StatusAccepted || !strings.Contains(string(refused.body), "maxConcurrentRuns") {
		t.Errorf("a run above the limit = %d %s", refused.code, refused.body)
	}

	var lastStart, firstEnd time.Time
	for _, id := range ids {
		run := e.waitRun(f.ws, id, 120*time.Second)
		requirePassed(t, run)
		if run.StartedAt == nil || run.FinishedAt == nil {
			t.Fatalf("run %s has no start or finish time", id)
		}
		if run.StartedAt.After(lastStart) {
			lastStart = *run.StartedAt
		}
		if firstEnd.IsZero() || run.FinishedAt.Before(firstEnd) {
			firstEnd = *run.FinishedAt
		}
	}
	if !lastStart.Before(firstEnd) {
		t.Errorf("the runs did not overlap: last started %s, first finished %s", lastStart, firstEnd)
	}
}
