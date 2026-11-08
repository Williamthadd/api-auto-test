package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
	"github.com/williamthadd/api-auto-test/apps/api/internal/scriptcheck"
)

// effectiveHooksScript is the script a request runs: its own, or the nearest
// ancestor collection's. nil means none. An explicitly empty script on the
// request counts as "no script" and falls back like an absent one.
func effectiveHooksScript(ctx context.Context, q *repository.Queries, wsID uint64, spec domain.RequestSpec, collectionID uint64) (*string, error) {
	if spec.HooksScript != nil && strings.TrimSpace(*spec.HooksScript) != "" {
		return spec.HooksScript, nil
	}
	id := collectionID
	for range domain.MaxCollectionDepth + 1 {
		c, err := q.GetCollection(ctx, repository.GetCollectionParams{ID: id, WorkspaceID: wsID})
		if err != nil {
			return nil, lookup(err, "collection")
		}
		if c.HooksScript.Valid && strings.TrimSpace(c.HooksScript.String) != "" {
			script := c.HooksScript.String
			return &script, nil
		}
		parent := repository.IDPtr(c.ParentID)
		if parent == nil {
			return nil, nil
		}
		id = *parent
	}
	return nil, nil
}

// scriptError turns checker findings into a validation error (field hooksScript,
// one message per finding, positioned in the user's file).
func scriptError(issues []domain.ScriptIssue) error {
	var v domain.Validator
	for _, i := range issues {
		if i.Line > 0 {
			v.Addf("hooksScript", "line %d:%d: %s", i.Line, i.Column, i.Message)
		} else {
			v.Addf("hooksScript", "%s", i.Message)
		}
	}
	return v.Err()
}

// ValidateHooks checks a hooks script without running it (syntax, with line
// numbers, and the import policy). Any workspace member may use it.
func (s *Service) ValidateHooks(_ context.Context, a domain.Actor, script string) (domain.ScriptValidation, error) {
	if err := a.Require(domain.RoleViewer); err != nil {
		return domain.ScriptValidation{}, err
	}
	var v domain.Validator
	domain.ValidateScript(&v, "script", &script, s.limits)
	if err := v.Err(); err != nil {
		return domain.ScriptValidation{}, err
	}
	issues := scriptcheck.Check(script)
	if issues == nil {
		issues = []domain.ScriptIssue{}
	}
	return domain.ScriptValidation{Valid: len(issues) == 0, Issues: issues}, nil
}

var datasetStrategies = []string{domain.StrategySequential, domain.StrategyRandom, domain.StrategyPerVU, domain.StrategyUniqueOnce}

// datasetSnapshot validates a dataset attachment and describes it for the run snapshot.
func (s *Service) datasetSnapshot(ctx context.Context, a domain.Actor, use domain.DatasetUse) (*domain.DatasetSnapshot, error) {
	if use.DatasetID == nil {
		if use.Strategy != "" || use.OnExhausted != "" {
			return nil, domain.Invalid("datasetId", "datasetStrategy and datasetOnExhausted need a datasetId")
		}
		return nil, nil
	}
	strategy := use.Strategy
	if strategy == "" {
		strategy = domain.StrategySequential
	}
	if !contains(datasetStrategies, strategy) {
		return nil, domain.Invalid("datasetStrategy", "must be one of %s", strings.Join(datasetStrategies, ", "))
	}
	onExhausted := use.OnExhausted
	switch onExhausted {
	case "":
		onExhausted = "stop"
	case "stop", "wrap":
	default:
		return nil, domain.Invalid("datasetOnExhausted", "must be stop or wrap")
	}
	ds, err := s.GetDataset(ctx, a, *use.DatasetID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, domain.Invalid("datasetId", "dataset not found in this workspace")
		}
		return nil, err
	}
	return &domain.DatasetSnapshot{
		ID: ds.ID, Name: ds.Name, Strategy: strategy, OnExhausted: onExhausted, Columns: ds.Columns, Rows: ds.RowCount,
	}, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// allowedHosts returns the workspace's verified allowlist when one is required
// (nil otherwise), so the engine can refuse a request URL a hook moved elsewhere.
func (s *Service) allowedHosts(ctx context.Context, q *repository.Queries, wsID uint64) ([]string, error) {
	if !s.runs.policy.RequireAllowlist {
		return nil, nil
	}
	hosts, err := q.ListVerifiedAllowlistHosts(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list allowlist: %w", err)
	}
	if hosts == nil {
		hosts = []string{}
	}
	return hosts, nil
}

// DryRun resolves a request through the engine, with the user's hooks, for a
// few iterations and returns what each would send (editor). With Send false the
// target is never contacted and authentication is not applied. It does not
// count against quotas.
func (s *Service) DryRun(ctx context.Context, a domain.Actor, requestID uint64, in domain.DryRunInput) (domain.DebugResult, error) {
	if err := s.runsReady(); err != nil {
		return domain.DebugResult{}, err
	}
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.DebugResult{}, err
	}
	if in.Iterations == 0 {
		in.Iterations = 1
	}
	if in.Iterations < 1 || in.Iterations > domain.MaxDryRunIterations {
		return domain.DebugResult{}, domain.Invalid("iterations", "must be between 1 and %d", domain.MaxDryRunIterations)
	}
	snap, err := s.buildRequestSnapshot(ctx, a, requestID, in.Request, in.EnvironmentID, in.DatasetUse)
	if err != nil {
		return domain.DebugResult{}, err
	}
	if snap.Request.Protocol == domain.ProtocolWebSocket {
		return domain.DebugResult{}, domain.Invalid("protocol", "dry runs are not available for WebSocket requests yet")
	}
	snap.Debug = &domain.DebugOptions{DryRun: !in.Send, Iterations: in.Iterations}
	return s.runDebug(ctx, a, snap, in.EnvironmentID, nil)
}

// marshalRows is the dataset.json the engine reads.
func marshalRows(rows []map[string]any) ([]byte, error) {
	if rows == nil {
		rows = []map[string]any{}
	}
	return json.Marshal(rows)
}
