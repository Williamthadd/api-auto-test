package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
)

// The methods in this file serve the MCP server (internal/mcpserver): an AI adds
// and changes requests and automation tests without a person looking at each
// one. They therefore keep duplicates out, refuse to break automation tests, and
// leave an audit entry.
// Each one locks the workspace first, so parallel calls cannot add the same
// request twice.

// NewRequest is one request to add.
type NewRequest struct {
	Spec domain.RequestSpec
	// VariantOf is the id of an existing request with the same endpoint. Naming
	// it says that a second request with other parameters is wanted.
	VariantOf *uint64
}

// AddedRequest is the outcome for one NewRequest: it was stored, or it was not
// because Duplicate already is.
type AddedRequest struct {
	Request   domain.Request // ID is 0 when it was not stored
	Duplicate *DuplicateRequestError
}

// DuplicateRequestError reports a request that already exists.
type DuplicateRequestError struct {
	Existing domain.Request
	// Identical is true when the existing request also sends the same.
	Identical bool
}

func (e *DuplicateRequestError) Error() string {
	return fmt.Sprintf("request %d already has this endpoint", e.Existing.ID)
}

// Is makes errors.Is(err, domain.ErrConflict) true.
func (e *DuplicateRequestError) Is(target error) bool { return target == domain.ErrConflict }

// requestIndex holds every request of a locked workspace with its fingerprint.
type requestIndex struct {
	matcher domain.RequestMatcher
	items   []indexedRequest
}

type indexedRequest struct {
	request domain.Request
	print   domain.RequestFingerprint
}

// loadRequestIndex locks the workspace. envs must be loaded before the
// transaction: a second connection inside it could wait for a pool that is full
// of calls waiting for this lock.
func loadRequestIndex(ctx context.Context, q *repository.Queries, a domain.Actor, envs []domain.Environment) (*requestIndex, error) {
	if _, err := q.LockWorkspace(ctx, a.WorkspaceID); err != nil {
		return nil, lookup(err, "workspace")
	}
	rows, err := q.ListRequestsInWorkspace(ctx, a.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list requests: %w", err)
	}
	idx := &requestIndex{matcher: domain.NewRequestMatcher(envs)}
	for _, row := range rows {
		r, err := decodeRequest(row)
		if err != nil {
			return nil, err
		}
		idx.add(r)
	}
	return idx, nil
}

func (idx *requestIndex) add(r domain.Request) {
	idx.items = append(idx.items, indexedRequest{request: r, print: idx.matcher.Fingerprint(&r.RequestSpec)})
}

// duplicate returns the request that makes spec a duplicate, or nil. A request
// with the same endpoint is accepted if variantOf names one that has it too.
func (idx *requestIndex) duplicate(spec *domain.RequestSpec, variantOf *uint64) *DuplicateRequestError {
	print := idx.matcher.Fingerprint(spec)
	var same *domain.Request
	variant := false
	for i := range idx.items {
		it := &idx.items[i]
		if !it.print.SameEndpoint(print) {
			continue
		}
		if it.print.Identical(print) {
			return &DuplicateRequestError{Existing: it.request, Identical: true}
		}
		if same == nil {
			same = &it.request
		}
		variant = variant || variantOf != nil && *variantOf == it.request.ID
	}
	if same == nil || variant {
		return nil
	}
	return &DuplicateRequestError{Existing: *same}
}

// ListRequests returns every request of the workspace in tree order.
func (s *Service) ListRequests(ctx context.Context, a domain.Actor) ([]domain.Request, error) {
	rows, err := s.store.ListRequestsInWorkspace(ctx, a.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list requests: %w", err)
	}
	out := make([]domain.Request, len(rows))
	for i, row := range rows {
		if out[i], err = decodeRequest(row); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// EnsureCollection returns the collection named name under parentID, creating it
// if there is none (editor). Names are compared without regard to case.
func (s *Service) EnsureCollection(ctx context.Context, a domain.Actor, parentID *uint64, name string) (c domain.Collection, created bool, err error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return c, false, err
	}
	spec := domain.CollectionSpec{Name: name}
	spec.Normalize()
	if err := spec.Validate(s.limits); err != nil {
		return c, false, err
	}
	var id uint64
	err = s.store.Tx(ctx, func(q *repository.Queries) error {
		if _, err := q.LockWorkspace(ctx, a.WorkspaceID); err != nil {
			return lookup(err, "workspace")
		}
		idx, err := loadCollectionIndex(ctx, q, a.WorkspaceID)
		if err != nil {
			return err
		}
		for _, sibling := range idx.siblings(parentID) {
			if strings.EqualFold(strings.TrimSpace(idx[sibling].Name), spec.Name) {
				id = sibling
				return nil
			}
		}
		if id, err = insertCollection(ctx, q, a, parentID, spec); err != nil {
			return err
		}
		created = true
		return s.audit(ctx, q, a, domain.AuditMCPCollectionCreate, "collection", id, map[string]any{"name": spec.Name})
	})
	if err != nil {
		return c, false, err
	}
	c, err = s.GetCollection(ctx, a, id)
	return c, created, err
}

var errPreview = errors.New("preview: nothing is stored")

// AddRequests stores requests in a collection, except those that already exist
// anywhere in the workspace (editor). If one of them is invalid, none is stored.
// With preview set nothing is stored, and the outcomes say what would be.
func (s *Service) AddRequests(ctx context.Context, a domain.Actor, collectionID uint64, items []NewRequest, preview bool) ([]AddedRequest, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return nil, err
	}
	envs, err := s.ListEnvironments(ctx, a)
	if err != nil {
		return nil, err
	}
	out := make([]AddedRequest, len(items))
	err = s.store.Tx(ctx, func(q *repository.Queries) error {
		idx, err := loadRequestIndex(ctx, q, a, envs)
		if err != nil {
			return err
		}
		if err := requireCollection(ctx, q, a.WorkspaceID, collectionID); err != nil {
			return err
		}
		columns := make([]requestColumns, len(items))
		var v domain.Validator
		for i := range items {
			columns[i], err = s.prepareRequest(ctx, q, a, &items[i].Spec)
			if err != nil && !errors.Is(err, domain.ErrInvalid) {
				return err
			}
			v.Merge(fmt.Sprintf("requests[%d]", i), err)
		}
		if err := v.Err(); err != nil {
			return err
		}
		for i, it := range items {
			r := domain.Request{CollectionID: collectionID, RequestSpec: it.Spec}
			if out[i].Duplicate = idx.duplicate(&it.Spec, it.VariantOf); out[i].Duplicate == nil && !preview {
				if r.ID, err = insertRequest(ctx, q, collectionID, it.Spec, columns[i]); err != nil {
					return err
				}
				if err := s.audit(ctx, q, a, domain.AuditMCPRequestCreate, "request", r.ID, map[string]any{"name": r.Name, "method": r.Method}); err != nil {
					return err
				}
			}
			out[i].Request = r
			if out[i].Duplicate == nil {
				idx.add(r) // the next items must differ from this one too
			}
		}
		if preview {
			return errPreview
		}
		return nil
	})
	if err != nil && !errors.Is(err, errPreview) {
		return nil, err
	}
	return out, nil
}

// EditRequest changes a request with edit, which gets the stored definition
// (editor). The change is refused with a DuplicateRequestError if it would make
// the request a duplicate of another one. It returns the request as it was and
// as it is now.
func (s *Service) EditRequest(ctx context.Context, a domain.Actor, id uint64, variantOf *uint64, edit func(*domain.RequestSpec) error) (before, after domain.Request, err error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return before, after, err
	}
	envs, err := s.ListEnvironments(ctx, a)
	if err != nil {
		return before, after, err
	}
	err = s.store.Tx(ctx, func(q *repository.Queries) error {
		idx, err := loadRequestIndex(ctx, q, a, envs)
		if err != nil {
			return err
		}
		at := slices.IndexFunc(idx.items, func(it indexedRequest) bool { return it.request.ID == id })
		if at < 0 {
			return domain.NotFound("request")
		}
		stored := idx.items[at]
		idx.items = slices.Delete(idx.items, at, at+1)

		// A copy: edit must not reach the lists of the stored definition.
		spec, err := cloneSpec(stored.request.RequestSpec)
		if err != nil {
			return err
		}
		if err := edit(&spec); err != nil {
			return err
		}
		columns, err := s.prepareRequest(ctx, q, a, &spec)
		if err != nil {
			return err
		}
		if d := idx.duplicate(&spec, variantOf); d != nil {
			// What was a variant before may stay one.
			moved := !idx.matcher.Fingerprint(&spec).SameEndpoint(stored.print)
			was := idx.duplicate(&stored.request.RequestSpec, variantOf)
			if moved || d.Identical && (was == nil || !was.Identical) {
				return d
			}
		}
		if err := replaceRequest(ctx, q, a, id, spec, columns); err != nil {
			return err
		}
		if err := s.audit(ctx, q, a, domain.AuditMCPRequestUpdate, "request", id, map[string]any{"name": spec.Name, "method": spec.Method}); err != nil {
			return err
		}
		row, err := q.GetRequest(ctx, repository.GetRequestParams{ID: id, WorkspaceID: a.WorkspaceID})
		if err != nil {
			return lookup(err, "request")
		}
		before = stored.request
		after, err = decodeRequest(row)
		return err
	})
	if err != nil {
		return domain.Request{}, domain.Request{}, err
	}
	return before, after, nil
}

func cloneSpec(spec domain.RequestSpec) (domain.RequestSpec, error) {
	b, err := json.Marshal(spec)
	if err != nil {
		return spec, fmt.Errorf("copy request: %w", err)
	}
	var out domain.RequestSpec
	if err := json.Unmarshal(b, &out); err != nil {
		return spec, fmt.Errorf("copy request: %w", err)
	}
	return out, nil
}

// RequestToRemove names a request by id and name; both must match, so a wrong
// id cannot delete something else.
type RequestToRemove struct {
	ID   uint64
	Name string
}

// RemoveRequests deletes requests, all or none (editor). Requests used by an
// automation test are kept: deleting them would break the test. It returns the
// deleted requests. With preview nothing is deleted: it returns what would be.
func (s *Service) RemoveRequests(ctx context.Context, a domain.Actor, items []RequestToRemove, preview bool) ([]domain.Request, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return nil, err
	}
	out := make([]domain.Request, len(items))
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		if _, err := q.LockWorkspace(ctx, a.WorkspaceID); err != nil {
			return lookup(err, "workspace")
		}
		flows, err := q.ListFlows(ctx, a.WorkspaceID)
		if err != nil {
			return fmt.Errorf("list flows: %w", err)
		}
		usedBy := map[uint64]string{}
		for _, row := range flows {
			f, err := toFlow(row)
			if err != nil {
				return err
			}
			for _, n := range f.Nodes {
				usedBy[n.RequestID] = f.Name
			}
		}
		var v domain.Validator
		for i, it := range items {
			field := fmt.Sprintf("requests[%d]", i)
			row, err := q.GetRequest(ctx, repository.GetRequestParams{ID: it.ID, WorkspaceID: a.WorkspaceID})
			if err != nil && !repository.IsNotFound(err) {
				return fmt.Errorf("load request: %w", err)
			}
			if !v.Check(err == nil, field+".id", "request not found in this workspace") {
				continue
			}
			v.Check(strings.TrimSpace(it.Name) == row.Name, field+".name", fmt.Sprintf("request %d is named %q", it.ID, row.Name))
			if flow, used := usedBy[it.ID]; used {
				v.Addf(field+".id", "is used by the automation test %q; remove it there first", flow)
			}
			if out[i], err = decodeRequest(row); err != nil {
				return err
			}
		}
		if err := v.Err(); err != nil || preview {
			return err
		}
		for _, it := range items {
			n, err := q.DeleteRequest(ctx, repository.DeleteRequestParams{ID: it.ID, WorkspaceID: a.WorkspaceID})
			if err := affected(n, err, "request"); err != nil {
				return err
			}
			if err := s.audit(ctx, q, a, domain.AuditMCPRequestDelete, "request", it.ID, map[string]any{"name": it.Name}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// AddFlow stores a new automation test (editor).
func (s *Service) AddFlow(ctx context.Context, a domain.Actor, spec domain.FlowSpec) (domain.Flow, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Flow{}, err
	}
	var out domain.Flow
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		if _, err := q.LockWorkspace(ctx, a.WorkspaceID); err != nil {
			return lookup(err, "workspace")
		}
		def, err := checkedFlow(ctx, q, a, &spec, nil)
		if err != nil {
			return err
		}
		res, err := q.CreateFlow(ctx, repository.CreateFlowParams{WorkspaceID: a.WorkspaceID, Name: spec.Name, Definition: def})
		if err != nil {
			return uniqueName(err, "automation test", spec.Name)
		}
		id, err := repository.LastInsertID(res)
		if err != nil {
			return err
		}
		if err := s.audit(ctx, q, a, domain.AuditMCPFlowCreate, "flow", id, map[string]any{"name": spec.Name}); err != nil {
			return err
		}
		out, err = loadFlow(ctx, q, a, id)
		return err
	})
	if err != nil {
		return domain.Flow{}, err
	}
	return out, nil
}

// EditFlow changes an automation test with edit, which gets the stored
// definition (editor). It returns the test as it was and as it is now.
func (s *Service) EditFlow(ctx context.Context, a domain.Actor, id uint64, edit func(*domain.FlowSpec) error) (before, after domain.Flow, err error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return before, after, err
	}
	err = s.store.Tx(ctx, func(q *repository.Queries) error {
		if _, err := q.LockWorkspace(ctx, a.WorkspaceID); err != nil {
			return lookup(err, "workspace")
		}
		stored, err := loadFlow(ctx, q, a, id)
		if err != nil {
			return err
		}
		spec, err := loadFlow(ctx, q, a, id) // a copy: edit must not reach the lists of the stored one
		if err != nil {
			return err
		}
		if err := edit(&spec.FlowSpec); err != nil {
			return err
		}
		def, err := checkedFlow(ctx, q, a, &spec.FlowSpec, stored.Nodes)
		if err != nil {
			return err
		}
		n, err := q.UpdateFlow(ctx, repository.UpdateFlowParams{Name: spec.Name, Definition: def, ID: id, WorkspaceID: a.WorkspaceID})
		if err != nil {
			return uniqueName(err, "automation test", spec.Name)
		}
		if err := affected(n, nil, "automation test"); err != nil {
			return err
		}
		if err := s.audit(ctx, q, a, domain.AuditMCPFlowUpdate, "flow", id, map[string]any{"name": spec.Name}); err != nil {
			return err
		}
		before = stored
		after, err = loadFlow(ctx, q, a, id)
		return err
	})
	if err != nil {
		return domain.Flow{}, domain.Flow{}, err
	}
	return before, after, nil
}

func loadFlow(ctx context.Context, q *repository.Queries, a domain.Actor, id uint64) (domain.Flow, error) {
	row, err := q.GetFlow(ctx, repository.GetFlowParams{ID: id, WorkspaceID: a.WorkspaceID})
	if err != nil {
		return domain.Flow{}, lookup(err, "automation test")
	}
	return toFlow(row)
}

// checkedFlow checks a test and returns what is stored of it. The workspace must
// be locked, so that RemoveRequests cannot delete one of its requests meanwhile.
func checkedFlow(ctx context.Context, q *repository.Queries, a domain.Actor, spec *domain.FlowSpec, known []domain.FlowNode) (json.RawMessage, error) {
	def, err := encodeFlow(spec)
	if err != nil {
		return nil, err
	}
	return def, checkFlowRequests(ctx, q, a, spec.Nodes, known)
}
