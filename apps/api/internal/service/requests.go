package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository/dbtypes"
)

// requestColumns is the storage form of a RequestSpec.
type requestColumns struct {
	protocol                       repository.RequestsProtocol
	method                         repository.RequestsMethod
	query, headers                 json.RawMessage
	cookies, ws, checks, settings  dbtypes.NullJSON
	fileScript                     dbtypes.NullJSON
	bodyType                       repository.RequestsBodyType
	body, gqlQuery, gqlVars, gqlOp sql.NullString
	authMode                       repository.RequestsAuthMode
	authProfileID                  sql.NullInt64
	hooks                          sql.NullString
}

func encodeRequest(r domain.RequestSpec) (requestColumns, error) {
	var c requestColumns
	var err error
	marshal := func(v any) []byte {
		if err != nil {
			return nil
		}
		var b []byte
		b, err = json.Marshal(v)
		return b
	}
	c.protocol = repository.RequestsProtocol(r.Protocol)
	c.method = repository.RequestsMethod(r.Method)
	c.query = marshal(r.QueryParams)
	c.headers = marshal(r.Headers)
	c.cookies = marshal(r.Cookies)
	c.checks = marshal(r.Checks)
	c.settings = marshal(r.Settings)
	if r.WS != nil {
		c.ws = marshal(r.WS)
	}
	if r.FileScript != nil {
		c.fileScript = marshal(r.FileScript)
	}
	if err != nil {
		return c, fmt.Errorf("encode request: %w", err)
	}
	c.bodyType = repository.RequestsBodyType(r.BodyType)
	switch r.BodyType {
	case domain.BodyFormURLEncoded, domain.BodyMultipart:
		form, ferr := domain.EncodeForm(r.Form)
		if ferr != nil {
			return c, fmt.Errorf("encode form: %w", ferr)
		}
		c.body = sql.NullString{String: form, Valid: true}
	default:
		c.body = repository.NullString(r.Body)
	}
	if r.GraphQL != nil {
		c.gqlQuery = sql.NullString{String: r.GraphQL.Query, Valid: true}
		c.gqlVars = sql.NullString{String: r.GraphQL.Variables, Valid: true}
		c.gqlOp = sql.NullString{String: r.GraphQL.OperationName, Valid: true}
	}
	c.authMode = repository.RequestsAuthMode(r.AuthMode)
	c.authProfileID = repository.NullID(r.AuthProfileID)
	c.hooks = repository.NullString(r.HooksScript)
	return c, nil
}

func decodeRequest(row repository.Request) (domain.Request, error) {
	r := domain.Request{
		ID: row.ID, CollectionID: row.CollectionID, SortOrder: row.SortOrder,
		Timestamps: domain.Timestamps{CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt},
	}
	spec := &r.RequestSpec
	spec.Name = row.Name
	spec.Protocol = domain.Protocol(row.Protocol)
	spec.Method = string(row.Method)
	spec.URL = row.Url
	spec.BodyType = domain.BodyType(row.BodyType)
	spec.InsecureSkipTLS = row.InsecureSkipTls
	spec.AuthMode = domain.AuthMode(row.AuthMode)
	spec.AuthProfileID = repository.IDPtr(row.AuthProfileID)
	spec.HooksScript = repository.StringPtr(row.HooksScript)
	spec.Settings = domain.DefaultRequestSettings()

	var err error
	unmarshal := func(b []byte, dst any) {
		if err == nil && len(b) > 0 {
			err = json.Unmarshal(b, dst)
		}
	}
	unmarshal(row.QueryParams, &spec.QueryParams)
	unmarshal(row.Headers, &spec.Headers)
	unmarshal(row.Cookies, &spec.Cookies)
	unmarshal(row.Checks, &spec.Checks)
	unmarshal(row.Settings, &spec.Settings)
	if row.WsConfig.Valid() {
		spec.WS = &domain.WSConfig{}
		unmarshal(row.WsConfig, spec.WS)
	}
	if row.FileScript.Valid() {
		spec.FileScript = &domain.FileScript{}
		unmarshal(row.FileScript, spec.FileScript)
	}
	switch spec.BodyType {
	case domain.BodyFormURLEncoded, domain.BodyMultipart:
		unmarshal([]byte(row.Body.String), &spec.Form)
	default:
		spec.Body = repository.StringPtr(row.Body)
	}
	if spec.Protocol == domain.ProtocolGraphQL {
		spec.GraphQL = &domain.GraphQL{Query: row.GraphqlQuery.String, Variables: row.GraphqlVariables.String, OperationName: row.GraphqlOperationName.String}
	}
	if err != nil {
		return domain.Request{}, fmt.Errorf("decode request %d: %w", row.ID, err)
	}
	spec.Normalize()
	return r, nil
}

func copyRequestParams(r repository.Request, collectionID uint64, name string, sort int32) repository.CreateRequestParams {
	return repository.CreateRequestParams{
		CollectionID: collectionID, Name: name, Protocol: r.Protocol, Method: r.Method, Url: r.Url,
		QueryParams: r.QueryParams, Headers: r.Headers, Cookies: r.Cookies, BodyType: r.BodyType, Body: r.Body,
		GraphqlQuery: r.GraphqlQuery, GraphqlVariables: r.GraphqlVariables, GraphqlOperationName: r.GraphqlOperationName,
		WsConfig: r.WsConfig, Checks: r.Checks, Settings: r.Settings, InsecureSkipTls: r.InsecureSkipTls,
		AuthMode: r.AuthMode, AuthProfileID: r.AuthProfileID, HooksScript: r.HooksScript, FileScript: r.FileScript, SortOrder: sort,
	}
}

func (s *Service) prepareRequest(ctx context.Context, q *repository.Queries, a domain.Actor, spec *domain.RequestSpec) (requestColumns, error) {
	spec.Normalize()
	if err := spec.Validate(s.limits); err != nil {
		return requestColumns{}, err
	}
	if spec.AuthMode == domain.AuthModeProfile {
		if err := requireAuthProfile(ctx, q, a.WorkspaceID, spec.AuthProfileID, "authProfileId"); err != nil {
			return requestColumns{}, err
		}
	}
	return encodeRequest(*spec)
}

func requireCollection(ctx context.Context, q *repository.Queries, wsID, id uint64) error {
	if _, err := q.GetCollection(ctx, repository.GetCollectionParams{ID: id, WorkspaceID: wsID}); err != nil {
		if repository.IsNotFound(err) {
			return domain.Invalid("collectionId", "collection not found in this workspace")
		}
		return fmt.Errorf("check collection: %w", err)
	}
	return nil
}

// insertRequest stores a prepared request at the end of a collection of the workspace.
func insertRequest(ctx context.Context, q *repository.Queries, collectionID uint64, spec domain.RequestSpec, c requestColumns) (uint64, error) {
	next, err := q.NextRequestSortOrder(ctx, collectionID)
	if err != nil {
		return 0, fmt.Errorf("next sort order: %w", err)
	}
	res, err := q.CreateRequest(ctx, repository.CreateRequestParams{
		CollectionID: collectionID, Name: spec.Name, Protocol: c.protocol, Method: c.method, Url: spec.URL,
		QueryParams: c.query, Headers: c.headers, Cookies: c.cookies, BodyType: c.bodyType, Body: c.body,
		GraphqlQuery: c.gqlQuery, GraphqlVariables: c.gqlVars, GraphqlOperationName: c.gqlOp,
		WsConfig: c.ws, Checks: c.checks, Settings: c.settings, InsecureSkipTls: spec.InsecureSkipTLS,
		AuthMode: c.authMode, AuthProfileID: c.authProfileID, HooksScript: c.hooks, FileScript: c.fileScript,
		SortOrder: int32(next), //nolint:gosec // small
	})
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	return repository.LastInsertID(res)
}

// replaceRequest overwrites a request of the actor's workspace with a prepared one.
func replaceRequest(ctx context.Context, q *repository.Queries, a domain.Actor, id uint64, spec domain.RequestSpec, c requestColumns) error {
	n, err := q.UpdateRequest(ctx, repository.UpdateRequestParams{
		Name: spec.Name, Protocol: c.protocol, Method: c.method, Url: spec.URL,
		QueryParams: c.query, Headers: c.headers, Cookies: c.cookies, BodyType: c.bodyType, Body: c.body,
		GraphqlQuery: c.gqlQuery, GraphqlVariables: c.gqlVars, GraphqlOperationName: c.gqlOp,
		WsConfig: c.ws, Checks: c.checks, Settings: c.settings, InsecureSkipTls: spec.InsecureSkipTLS,
		AuthMode: c.authMode, AuthProfileID: c.authProfileID, HooksScript: c.hooks, FileScript: c.fileScript,
		ID: id, WorkspaceID: a.WorkspaceID,
	})
	return affected(n, err, "request")
}

// GetRequest returns a full request definition.
func (s *Service) GetRequest(ctx context.Context, a domain.Actor, id uint64) (domain.Request, error) {
	row, err := s.store.GetRequest(ctx, repository.GetRequestParams{ID: id, WorkspaceID: a.WorkspaceID})
	if err != nil {
		return domain.Request{}, lookup(err, "request")
	}
	return decodeRequest(row)
}

// CreateRequest adds a request to a collection (editor).
func (s *Service) CreateRequest(ctx context.Context, a domain.Actor, collectionID uint64, spec domain.RequestSpec) (domain.Request, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Request{}, err
	}
	var id uint64
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		if err := requireCollection(ctx, q, a.WorkspaceID, collectionID); err != nil {
			return err
		}
		c, err := s.prepareRequest(ctx, q, a, &spec)
		if err != nil {
			return err
		}
		id, err = insertRequest(ctx, q, collectionID, spec, c)
		return err
	})
	if err != nil {
		return domain.Request{}, err
	}
	return s.GetRequest(ctx, a, id)
}

// UpdateRequest replaces a request definition (editor).
func (s *Service) UpdateRequest(ctx context.Context, a domain.Actor, id uint64, spec domain.RequestSpec) (domain.Request, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Request{}, err
	}
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		c, err := s.prepareRequest(ctx, q, a, &spec)
		if err != nil {
			return err
		}
		return replaceRequest(ctx, q, a, id, spec, c)
	})
	if err != nil {
		return domain.Request{}, err
	}
	return s.GetRequest(ctx, a, id)
}

// DeleteRequest deletes a request (editor). Runs keep their snapshots.
func (s *Service) DeleteRequest(ctx context.Context, a domain.Actor, id uint64) error {
	if err := a.Require(domain.RoleEditor); err != nil {
		return err
	}
	n, err := s.store.DeleteRequest(ctx, repository.DeleteRequestParams{ID: id, WorkspaceID: a.WorkspaceID})
	return affected(n, err, "request")
}

// MoveRequest moves a request to a collection and position (editor).
func (s *Service) MoveRequest(ctx context.Context, a domain.Actor, id uint64, mv domain.Move) (domain.Request, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Request{}, err
	}
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		if _, err := q.GetRequest(ctx, repository.GetRequestParams{ID: id, WorkspaceID: a.WorkspaceID}); err != nil {
			return lookup(err, "request")
		}
		if err := requireCollection(ctx, q, a.WorkspaceID, mv.CollectionID); err != nil {
			return err
		}
		all, err := q.ListRequestSummaries(ctx, a.WorkspaceID)
		if err != nil {
			return fmt.Errorf("list requests: %w", err)
		}
		var ids []uint64
		for _, r := range all { // already ordered by collection, sort_order, id
			if r.CollectionID == mv.CollectionID {
				ids = append(ids, r.ID)
			}
		}
		for pos, rid := range insertAt(ids, id, mv.Position) {
			if _, err := q.SetRequestPosition(ctx, repository.SetRequestPositionParams{
				CollectionID: mv.CollectionID, SortOrder: int32(pos), ID: rid, WorkspaceID: a.WorkspaceID, //nolint:gosec // small
			}); err != nil {
				return fmt.Errorf("reorder requests: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return domain.Request{}, err
	}
	return s.GetRequest(ctx, a, id)
}

// DuplicateRequest copies a request right after the original (editor).
func (s *Service) DuplicateRequest(ctx context.Context, a domain.Actor, id uint64) (domain.Request, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Request{}, err
	}
	var newID uint64
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		row, err := q.GetRequest(ctx, repository.GetRequestParams{ID: id, WorkspaceID: a.WorkspaceID})
		if err != nil {
			return lookup(err, "request")
		}
		res, err := q.CreateRequest(ctx, copyRequestParams(row, row.CollectionID, copyName(row.Name), row.SortOrder))
		if err != nil {
			return fmt.Errorf("copy request: %w", err)
		}
		if newID, err = repository.LastInsertID(res); err != nil {
			return err
		}
		// Place the copy directly after the original.
		all, err := q.ListRequestSummaries(ctx, a.WorkspaceID)
		if err != nil {
			return fmt.Errorf("list requests: %w", err)
		}
		var ids []uint64
		for _, r := range all {
			if r.CollectionID == row.CollectionID && r.ID != newID {
				ids = append(ids, r.ID)
			}
		}
		pos := slices.Index(ids, id) + 1
		for i, rid := range insertAt(ids, newID, pos) {
			if _, err := q.SetRequestPosition(ctx, repository.SetRequestPositionParams{
				CollectionID: row.CollectionID, SortOrder: int32(i), ID: rid, WorkspaceID: a.WorkspaceID, //nolint:gosec // small
			}); err != nil {
				return fmt.Errorf("reorder requests: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return domain.Request{}, err
	}
	return s.GetRequest(ctx, a, newID)
}
