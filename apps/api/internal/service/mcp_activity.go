package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository/dbtypes"
)

const (
	// MaxActivitiesPage is the largest page of MCP activities a list returns.
	MaxActivitiesPage = 100
	// mcpCallTime is longer than any tool call can take (the HTTP server's write
	// timeout is shorter), so a call that is older and not finished never will be.
	mcpCallTime = 2 * time.Minute
)

// MCPActivityOutcome is how a recorded call ended. Everything in it must be
// masked by the caller.
type MCPActivityOutcome struct {
	Status   domain.MCPStatus
	Summary  string
	Detail   *domain.MCPActivityDetail
	Duration time.Duration
}

// StartMCPActivity records that an AI tool is about to call a tool of the MCP
// server, whatever the member's role is, and returns the id to finish it with.
func (s *Service) StartMCPActivity(ctx context.Context, a domain.Actor, tool string, action domain.MCPAction, summary, client string) (uint64, error) {
	id, err := s.store.InsertMCPActivity(ctx, repository.InsertMCPActivityParams{WorkspaceID: a.WorkspaceID, UserID: repository.SomeID(a.UserID),
		Tool: tool, Action: repository.McpActivitiesAction(action), Summary: summary, Client: client})
	if err != nil {
		return 0, fmt.Errorf("record mcp activity: %w", err)
	}
	return uint64(id), nil //nolint:gosec // an AUTO_INCREMENT id
}

// FinishMCPActivity records how a started call ended.
func (s *Service) FinishMCPActivity(ctx context.Context, a domain.Actor, id uint64, o MCPActivityOutcome) error {
	var detail dbtypes.NullJSON
	if o.Detail != nil {
		b, err := json.Marshal(o.Detail)
		if err != nil {
			return fmt.Errorf("mcp activity detail: %w", err)
		}
		detail = b
	}
	ms := min(o.Duration.Milliseconds(), math.MaxInt32)
	n, err := s.store.FinishMCPActivity(ctx, repository.FinishMCPActivityParams{ID: id, WorkspaceID: a.WorkspaceID,
		Status: repository.McpActivitiesStatus(o.Status), Summary: o.Summary, Detail: detail, DurationMs: sql.NullInt32{Int32: int32(ms), Valid: true}}) //nolint:gosec // bounded above
	return affected(n, err, "mcp activity")
}

// activityFilters are the views of the activity log.
var activityFilters = map[string]struct {
	actions  []repository.McpActivitiesAction
	statuses []repository.McpActivitiesStatus
}{
	"": {repository.AllMcpActivitiesActionValues(), repository.AllMcpActivitiesStatusValues()},
	// What changed something, or may have: a call that failed or was cut off is not known to have changed nothing.
	"changes": {
		[]repository.McpActivitiesAction{repository.McpActivitiesActionCreate, repository.McpActivitiesActionUpdate, repository.McpActivitiesActionDelete},
		[]repository.McpActivitiesStatus{repository.McpActivitiesStatusStarted, repository.McpActivitiesStatusDone, repository.McpActivitiesStatusFailed},
	},
	"reads": {[]repository.McpActivitiesAction{repository.McpActivitiesActionRead}, repository.AllMcpActivitiesStatusValues()},
	"problems": {repository.AllMcpActivitiesActionValues(),
		[]repository.McpActivitiesStatus{repository.McpActivitiesStatusStarted, repository.McpActivitiesStatusRefused, repository.McpActivitiesStatusFailed}},
}

// ListMCPActivities returns a page of what AI tools did in the workspace,
// newest first and without details, and the total number.
func (s *Service) ListMCPActivities(ctx context.Context, a domain.Actor, filter string, page, limit int) ([]domain.MCPActivity, int64, error) {
	f, ok := activityFilters[filter]
	if !ok {
		return nil, 0, domain.Invalid("filter", "must be changes, reads or problems")
	}
	if page < 1 || page > MaxRunPageNumber {
		return nil, 0, domain.Invalid("page", "must be between 1 and %d", MaxRunPageNumber)
	}
	if limit < 1 || limit > MaxActivitiesPage {
		return nil, 0, domain.Invalid("limit", "must be between 1 and %d", MaxActivitiesPage)
	}
	total, err := s.store.CountMCPActivities(ctx, repository.CountMCPActivitiesParams{WorkspaceID: a.WorkspaceID, Actions: f.actions, Statuses: f.statuses})
	if err != nil {
		return nil, 0, fmt.Errorf("count mcp activities: %w", err)
	}
	rows, err := s.store.ListMCPActivities(ctx, repository.ListMCPActivitiesParams{WorkspaceID: a.WorkspaceID, Actions: f.actions, Statuses: f.statuses,
		Limit: int32(limit), Offset: int32((page - 1) * limit)}) //nolint:gosec // both bounded above
	if err != nil {
		return nil, 0, fmt.Errorf("list mcp activities: %w", err)
	}
	out := make([]domain.MCPActivity, len(rows))
	for i, r := range rows {
		out[i] = toMCPActivity(repository.McpActivity{ID: r.ID, UserID: r.UserID, Tool: r.Tool, Action: r.Action, Status: r.Status,
			Summary: r.Summary, Client: r.Client, DurationMs: r.DurationMs, CreatedAt: r.CreatedAt})
	}
	return out, total, nil
}

// GetMCPActivity returns one activity with its details.
func (s *Service) GetMCPActivity(ctx context.Context, a domain.Actor, id uint64) (domain.MCPActivity, error) {
	row, err := s.store.GetMCPActivity(ctx, repository.GetMCPActivityParams{ID: id, WorkspaceID: a.WorkspaceID})
	if err != nil {
		return domain.MCPActivity{}, lookup(err, "activity")
	}
	out := toMCPActivity(row)
	out.Detail = &domain.MCPActivityDetail{}
	if row.Detail.Valid() {
		if err := json.Unmarshal(row.Detail, out.Detail); err != nil {
			return domain.MCPActivity{}, fmt.Errorf("decode mcp activity: %w", err)
		}
	}
	return out, nil
}

func toMCPActivity(r repository.McpActivity) domain.MCPActivity {
	out := domain.MCPActivity{ID: r.ID, UserID: repository.IDPtr(r.UserID), Tool: r.Tool, Action: domain.MCPAction(r.Action), Status: domain.MCPStatus(r.Status),
		Summary: r.Summary, Client: r.Client, CreatedAt: r.CreatedAt}
	if r.DurationMs.Valid {
		ms := int64(r.DurationMs.Int32)
		out.DurationMs = &ms
	}
	if out.Status == domain.MCPStarted && time.Since(r.CreatedAt) > mcpCallTime {
		out.Status = domain.MCPInterrupted
	}
	return out
}
