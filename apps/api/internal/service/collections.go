package service

import (
	"context"
	"fmt"
	"slices"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
)

func toCollection(c repository.Collection) domain.Collection {
	return domain.Collection{
		ID:        c.ID,
		ParentID:  repository.IDPtr(c.ParentID),
		SortOrder: c.SortOrder,
		CollectionSpec: domain.CollectionSpec{
			Name:          c.Name,
			AuthProfileID: repository.IDPtr(c.AuthProfileID),
			HooksScript:   repository.StringPtr(c.HooksScript),
		},
		Timestamps: domain.Timestamps{CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt},
	}
}

// Tree returns every collection and request summary of the workspace.
func (s *Service) Tree(ctx context.Context, a domain.Actor) (domain.CollectionTree, error) {
	cols, err := s.store.ListCollections(ctx, a.WorkspaceID)
	if err != nil {
		return domain.CollectionTree{}, fmt.Errorf("list collections: %w", err)
	}
	reqs, err := s.store.ListRequestSummaries(ctx, a.WorkspaceID)
	if err != nil {
		return domain.CollectionTree{}, fmt.Errorf("list requests: %w", err)
	}
	tree := domain.CollectionTree{Collections: make([]domain.Collection, len(cols)), Requests: make([]domain.RequestSummary, len(reqs))}
	for i, c := range cols {
		tree.Collections[i] = toCollection(c)
	}
	for i, r := range reqs {
		tree.Requests[i] = domain.RequestSummary{ID: r.ID, CollectionID: r.CollectionID, Name: r.Name,
			Protocol: domain.Protocol(r.Protocol), Method: string(r.Method), SortOrder: r.SortOrder}
	}
	return tree, nil
}

// GetCollection returns one collection.
func (s *Service) GetCollection(ctx context.Context, a domain.Actor, id uint64) (domain.Collection, error) {
	c, err := s.store.GetCollection(ctx, repository.GetCollectionParams{ID: id, WorkspaceID: a.WorkspaceID})
	if err != nil {
		return domain.Collection{}, lookup(err, "collection")
	}
	return toCollection(c), nil
}

// requireAuthProfile verifies that a referenced auth profile belongs to the
// workspace (foreign keys alone would accept another workspace's profile).
func requireAuthProfile(ctx context.Context, q *repository.Queries, wsID uint64, id *uint64, field string) error {
	if id == nil {
		return nil
	}
	if _, err := q.GetAuthProfile(ctx, repository.GetAuthProfileParams{ID: *id, WorkspaceID: wsID}); err != nil {
		if repository.IsNotFound(err) {
			return domain.Invalid(field, "auth profile not found in this workspace")
		}
		return fmt.Errorf("check auth profile: %w", err)
	}
	return nil
}

// collectionIndex maps id → collection for depth and cycle checks.
type collectionIndex map[uint64]repository.Collection

func loadCollectionIndex(ctx context.Context, q *repository.Queries, wsID uint64) (collectionIndex, error) {
	rows, err := q.ListCollections(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list collections: %w", err)
	}
	idx := make(collectionIndex, len(rows))
	for _, r := range rows {
		idx[r.ID] = r
	}
	return idx, nil
}

// depth is 1 for a root collection.
func (idx collectionIndex) depth(id uint64) int {
	d := 0
	cur, ok := idx[id]
	for ok && d <= domain.MaxCollectionDepth+1 { // bound guards against corrupt cycles
		d++
		p := repository.IDPtr(cur.ParentID)
		if p == nil {
			break
		}
		cur, ok = idx[*p]
	}
	return d
}

// siblings returns the ids under parentID ordered by sort_order, then id.
func (idx collectionIndex) siblings(parentID *uint64) []uint64 {
	var list []repository.Collection
	for _, c := range idx {
		p := repository.IDPtr(c.ParentID)
		if (p == nil && parentID == nil) || (p != nil && parentID != nil && *p == *parentID) {
			list = append(list, c)
		}
	}
	slices.SortFunc(list, func(x, y repository.Collection) int {
		if x.SortOrder != y.SortOrder {
			return int(x.SortOrder) - int(y.SortOrder)
		}
		return cmpID(x.ID, y.ID)
	})
	ids := make([]uint64, len(list))
	for i, c := range list {
		ids[i] = c.ID
	}
	return ids
}

func cmpID(x, y uint64) int {
	switch {
	case x < y:
		return -1
	case x > y:
		return 1
	}
	return 0
}

// setCollectionOrder writes parent and 0..n sort orders for ids.
func setCollectionOrder(ctx context.Context, q *repository.Queries, wsID uint64, parentID *uint64, ids []uint64) error {
	for pos, cid := range ids {
		if _, err := q.SetCollectionPosition(ctx, repository.SetCollectionPositionParams{
			ParentID: repository.NullID(parentID), SortOrder: int32(pos), ID: cid, WorkspaceID: wsID, //nolint:gosec // small
		}); err != nil {
			return fmt.Errorf("reorder collections: %w", err)
		}
	}
	return nil
}

// subtree returns id and all its descendants, parents before children.
func (idx collectionIndex) subtree(id uint64) []uint64 {
	children := map[uint64][]uint64{}
	for _, c := range idx {
		if p := repository.IDPtr(c.ParentID); p != nil {
			children[*p] = append(children[*p], c.ID)
		}
	}
	for k := range children {
		slices.SortFunc(children[k], func(x, y uint64) int {
			return int(idx[x].SortOrder) - int(idx[y].SortOrder)
		})
	}
	out := []uint64{id}
	for i := 0; i < len(out); i++ {
		out = append(out, children[out[i]]...)
	}
	return out
}

func (idx collectionIndex) height(id uint64) int {
	h := 0
	for _, d := range idx.subtree(id) {
		h = max(h, idx.depth(d)-idx.depth(id)+1)
	}
	return h
}

// CreateCollection creates a collection under parentID (nil = root) (editor).
func (s *Service) CreateCollection(ctx context.Context, a domain.Actor, parentID *uint64, spec domain.CollectionSpec) (domain.Collection, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Collection{}, err
	}
	spec.Normalize()
	if err := spec.Validate(s.limits); err != nil {
		return domain.Collection{}, err
	}
	var id uint64
	err := s.store.Tx(ctx, func(q *repository.Queries) (err error) {
		id, err = insertCollection(ctx, q, a, parentID, spec)
		return err
	})
	if err != nil {
		return domain.Collection{}, err
	}
	return s.GetCollection(ctx, a, id)
}

// insertCollection stores a validated collection as the last one under parentID.
func insertCollection(ctx context.Context, q *repository.Queries, a domain.Actor, parentID *uint64, spec domain.CollectionSpec) (uint64, error) {
	if parentID != nil {
		idx, err := loadCollectionIndex(ctx, q, a.WorkspaceID)
		if err != nil {
			return 0, err
		}
		if _, ok := idx[*parentID]; !ok {
			return 0, domain.Invalid("parentId", "collection not found in this workspace")
		}
		if idx.depth(*parentID)+1 > domain.MaxCollectionDepth {
			return 0, domain.Invalid("parentId", "collections can be nested at most %d levels", domain.MaxCollectionDepth)
		}
	}
	if err := requireAuthProfile(ctx, q, a.WorkspaceID, spec.AuthProfileID, "authProfileId"); err != nil {
		return 0, err
	}
	next, err := q.NextCollectionSortOrder(ctx, repository.NextCollectionSortOrderParams{WorkspaceID: a.WorkspaceID, ParentID: repository.NullID(parentID)})
	if err != nil {
		return 0, fmt.Errorf("next sort order: %w", err)
	}
	res, err := q.CreateCollection(ctx, repository.CreateCollectionParams{
		WorkspaceID: a.WorkspaceID, ParentID: repository.NullID(parentID), Name: spec.Name,
		AuthProfileID: repository.NullID(spec.AuthProfileID), HooksScript: repository.NullString(spec.HooksScript),
		SortOrder: int32(next), //nolint:gosec // sort orders are small
	})
	if err != nil {
		return 0, fmt.Errorf("create collection: %w", err)
	}
	return repository.LastInsertID(res)
}

// UpdateCollection replaces a collection's name, auth profile and hooks (editor).
func (s *Service) UpdateCollection(ctx context.Context, a domain.Actor, id uint64, spec domain.CollectionSpec) (domain.Collection, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Collection{}, err
	}
	spec.Normalize()
	if err := spec.Validate(s.limits); err != nil {
		return domain.Collection{}, err
	}
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		if err := requireAuthProfile(ctx, q, a.WorkspaceID, spec.AuthProfileID, "authProfileId"); err != nil {
			return err
		}
		n, err := q.UpdateCollection(ctx, repository.UpdateCollectionParams{
			Name: spec.Name, AuthProfileID: repository.NullID(spec.AuthProfileID), HooksScript: repository.NullString(spec.HooksScript),
			ID: id, WorkspaceID: a.WorkspaceID,
		})
		return affected(n, err, "collection")
	})
	if err != nil {
		return domain.Collection{}, err
	}
	return s.GetCollection(ctx, a, id)
}

// DeleteCollection deletes a collection with its sub-collections and requests (editor).
func (s *Service) DeleteCollection(ctx context.Context, a domain.Actor, id uint64) error {
	if err := a.Require(domain.RoleEditor); err != nil {
		return err
	}
	n, err := s.store.DeleteCollection(ctx, repository.DeleteCollectionParams{ID: id, WorkspaceID: a.WorkspaceID})
	return affected(n, err, "collection")
}

// insertAt returns ids with moving placed at position (clamped).
func insertAt(ids []uint64, moving uint64, position int) []uint64 {
	out := slices.DeleteFunc(slices.Clone(ids), func(x uint64) bool { return x == moving })
	position = min(max(position, 0), len(out))
	return slices.Insert(out, position, moving)
}

// MoveCollection re-parents and/or reorders a collection (editor).
func (s *Service) MoveCollection(ctx context.Context, a domain.Actor, id uint64, mv domain.Move) (domain.Collection, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Collection{}, err
	}
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		idx, err := loadCollectionIndex(ctx, q, a.WorkspaceID)
		if err != nil {
			return err
		}
		if _, ok := idx[id]; !ok {
			return domain.NotFound("collection")
		}
		if mv.ParentID != nil {
			if _, ok := idx[*mv.ParentID]; !ok {
				return domain.Invalid("parentId", "collection not found in this workspace")
			}
			if slices.Contains(idx.subtree(id), *mv.ParentID) {
				return domain.Invalid("parentId", "a collection cannot be moved into itself or its descendants")
			}
			if idx.depth(*mv.ParentID)+idx.height(id) > domain.MaxCollectionDepth {
				return domain.Invalid("parentId", "collections can be nested at most %d levels", domain.MaxCollectionDepth)
			}
		}
		return setCollectionOrder(ctx, q, a.WorkspaceID, mv.ParentID, insertAt(idx.siblings(mv.ParentID), id, mv.Position))
	})
	if err != nil {
		return domain.Collection{}, err
	}
	return s.GetCollection(ctx, a, id)
}

// DuplicateCollection deep-copies a collection with its sub-collections and
// requests, placing the copy right after the original (editor).
func (s *Service) DuplicateCollection(ctx context.Context, a domain.Actor, id uint64) (domain.Collection, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Collection{}, err
	}
	var rootCopy uint64
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		idx, err := loadCollectionIndex(ctx, q, a.WorkspaceID)
		if err != nil {
			return err
		}
		orig, ok := idx[id]
		if !ok {
			return domain.NotFound("collection")
		}
		reqs, err := q.ListRequestsInWorkspace(ctx, a.WorkspaceID)
		if err != nil {
			return fmt.Errorf("list requests: %w", err)
		}
		byCollection := map[uint64][]repository.Request{}
		for _, r := range reqs {
			byCollection[r.CollectionID] = append(byCollection[r.CollectionID], r)
		}

		newIDs := map[uint64]uint64{}
		for _, oldID := range idx.subtree(id) {
			c := idx[oldID]
			params := repository.CreateCollectionParams{
				WorkspaceID: a.WorkspaceID, ParentID: c.ParentID, Name: c.Name,
				AuthProfileID: c.AuthProfileID, HooksScript: c.HooksScript, SortOrder: c.SortOrder,
			}
			if oldID == id {
				params.Name = copyName(c.Name)
			} else {
				params.ParentID = repository.SomeID(newIDs[uint64(c.ParentID.Int64)]) //nolint:gosec // valid ids
			}
			res, err := q.CreateCollection(ctx, params)
			if err != nil {
				return fmt.Errorf("copy collection: %w", err)
			}
			nid, err := repository.LastInsertID(res)
			if err != nil {
				return err
			}
			newIDs[oldID] = nid
			for _, r := range byCollection[oldID] {
				if _, err := q.CreateRequest(ctx, copyRequestParams(r, nid, r.Name, r.SortOrder)); err != nil {
					return fmt.Errorf("copy request: %w", err)
				}
			}
		}
		rootCopy = newIDs[id]
		// Place the copy directly after the original.
		parent := repository.IDPtr(orig.ParentID)
		sibs := idx.siblings(parent)
		return setCollectionOrder(ctx, q, a.WorkspaceID, parent, insertAt(sibs, rootCopy, slices.Index(sibs, id)+1))
	})
	if err != nil {
		return domain.Collection{}, err
	}
	return s.GetCollection(ctx, a, rootCopy)
}

func copyName(name string) string {
	const suffix = " (copy)"
	if len(name)+len(suffix) > domain.MaxNameLen {
		name = name[:domain.MaxNameLen-len(suffix)]
	}
	return name + suffix
}
