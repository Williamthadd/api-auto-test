package service

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
)

func toVariable(v repository.EnvironmentVariable) domain.Variable {
	if v.IsSecret {
		return domain.Variable{Key: v.VarKey, IsSecret: true, HasValue: v.SecretID.Valid}
	}
	val := v.VarValue.String
	return domain.Variable{Key: v.VarKey, Value: &val}
}

func toEnvironment(e repository.Environment, vars []repository.EnvironmentVariable) domain.Environment {
	out := domain.Environment{ID: e.ID, Name: e.Name, Variables: make([]domain.Variable, 0, len(vars)),
		Timestamps: domain.Timestamps{CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt}}
	for _, v := range vars {
		out.Variables = append(out.Variables, toVariable(v))
	}
	return out
}

// ListEnvironments returns all environments with their variables (secret values omitted).
func (s *Service) ListEnvironments(ctx context.Context, a domain.Actor) ([]domain.Environment, error) {
	envs, err := s.store.ListEnvironments(ctx, a.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list environments: %w", err)
	}
	vars, err := s.store.ListWorkspaceEnvironmentVariables(ctx, a.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list variables: %w", err)
	}
	byEnv := map[uint64][]repository.EnvironmentVariable{}
	for _, v := range vars {
		byEnv[v.EnvironmentID] = append(byEnv[v.EnvironmentID], v)
	}
	out := make([]domain.Environment, len(envs))
	for i, e := range envs {
		out[i] = toEnvironment(e, byEnv[e.ID])
	}
	return out, nil
}

// GetEnvironment returns one environment (secret values omitted).
func (s *Service) GetEnvironment(ctx context.Context, a domain.Actor, id uint64) (domain.Environment, error) {
	e, err := s.store.GetEnvironment(ctx, repository.GetEnvironmentParams{ID: id, WorkspaceID: a.WorkspaceID})
	if err != nil {
		return domain.Environment{}, lookup(err, "environment")
	}
	vars, err := s.store.ListEnvironmentVariables(ctx, repository.ListEnvironmentVariablesParams{EnvironmentID: id, WorkspaceID: a.WorkspaceID})
	if err != nil {
		return domain.Environment{}, fmt.Errorf("list variables: %w", err)
	}
	return toEnvironment(e, vars), nil
}

// CreateEnvironment creates an environment with its variables (editor).
func (s *Service) CreateEnvironment(ctx context.Context, a domain.Actor, in domain.EnvironmentInput) (domain.Environment, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Environment{}, err
	}
	if err := in.Validate(); err != nil {
		return domain.Environment{}, err
	}
	var id uint64
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		res, err := q.CreateEnvironment(ctx, repository.CreateEnvironmentParams{WorkspaceID: a.WorkspaceID, Name: in.Name})
		if err != nil {
			return uniqueName(err, "environment", in.Name)
		}
		if id, err = repository.LastInsertID(res); err != nil {
			return err
		}
		return s.applyVariables(ctx, q, a, id, in.Variables, nil)
	})
	if err != nil {
		return domain.Environment{}, err
	}
	return s.GetEnvironment(ctx, a, id)
}

// UpdateEnvironment replaces the name and full variable list (editor). A
// secret variable sent without a value keeps its stored secret.
func (s *Service) UpdateEnvironment(ctx context.Context, a domain.Actor, id uint64, in domain.EnvironmentInput) (domain.Environment, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Environment{}, err
	}
	if err := in.Validate(); err != nil {
		return domain.Environment{}, err
	}
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		n, err := q.UpdateEnvironment(ctx, repository.UpdateEnvironmentParams{Name: in.Name, ID: id, WorkspaceID: a.WorkspaceID})
		if err != nil {
			return uniqueName(err, "environment", in.Name)
		}
		if err := affected(n, nil, "environment"); err != nil {
			return err
		}
		existing, err := q.ListEnvironmentVariables(ctx, repository.ListEnvironmentVariablesParams{EnvironmentID: id, WorkspaceID: a.WorkspaceID})
		if err != nil {
			return fmt.Errorf("list variables: %w", err)
		}
		return s.applyVariables(ctx, q, a, id, in.Variables, existing)
	})
	if err != nil {
		return domain.Environment{}, err
	}
	return s.GetEnvironment(ctx, a, id)
}

// applyVariables reconciles stored variables with the desired list,
// encrypting secret values and auditing every secret change (keys only).
func (s *Service) applyVariables(ctx context.Context, q *repository.Queries, a domain.Actor, envID uint64,
	desired []domain.VariableInput, existing []repository.EnvironmentVariable,
) error {
	current := make(map[string]repository.EnvironmentVariable, len(existing))
	for _, v := range existing {
		current[v.VarKey] = v
	}
	var dropSecrets []uint64
	auditSecret := func(action, key string) error {
		return s.audit(ctx, q, a, action, "environment", envID, map[string]any{"key": key})
	}

	var v domain.Validator
	for i, in := range desired {
		ex, had := current[in.Key]
		delete(current, in.Key)
		hadSecret := had && ex.IsSecret && ex.SecretID.Valid

		var (
			value    sql.NullString
			secretID sql.NullInt64
		)
		switch {
		case !in.IsSecret:
			value = sql.NullString{String: *in.Value, Valid: true}
			if hadSecret {
				dropSecrets = append(dropSecrets, uint64(ex.SecretID.Int64)) //nolint:gosec // valid id
				if err := auditSecret(domain.AuditSecretDelete, in.Key); err != nil {
					return err
				}
			}
		case in.Value == nil:
			if !hadSecret {
				v.Addf(fmt.Sprintf("variables[%d].value", i), "is required for a new secret")
				continue
			}
			secretID = ex.SecretID
			if had && !ex.VarValue.Valid {
				continue // unchanged secret
			}
		default:
			if hadSecret {
				secretID = ex.SecretID
				if err := s.updateSecret(ctx, q, a.WorkspaceID, uint64(ex.SecretID.Int64), *in.Value); err != nil { //nolint:gosec // valid id
					return err
				}
				if err := auditSecret(domain.AuditSecretUpdate, in.Key); err != nil {
					return err
				}
			} else {
				sid, err := s.createSecret(ctx, q, a.WorkspaceID, *in.Value)
				if err != nil {
					return err
				}
				secretID = repository.SomeID(sid)
				if err := auditSecret(domain.AuditSecretCreate, in.Key); err != nil {
					return err
				}
			}
		}

		if had {
			if err := q.UpdateEnvironmentVariable(ctx, repository.UpdateEnvironmentVariableParams{
				VarValue: value, IsSecret: in.IsSecret, SecretID: secretID, ID: ex.ID, EnvironmentID: envID,
			}); err != nil {
				return fmt.Errorf("update variable: %w", err)
			}
		} else if err := q.InsertEnvironmentVariable(ctx, repository.InsertEnvironmentVariableParams{
			EnvironmentID: envID, VarKey: in.Key, VarValue: value, IsSecret: in.IsSecret, SecretID: secretID,
		}); err != nil {
			return fmt.Errorf("insert variable: %w", err)
		}
	}
	if err := v.Err(); err != nil {
		return err
	}

	for key, ex := range current { // removed variables
		if err := q.DeleteEnvironmentVariable(ctx, repository.DeleteEnvironmentVariableParams{ID: ex.ID, EnvironmentID: envID}); err != nil {
			return fmt.Errorf("delete variable: %w", err)
		}
		if ex.IsSecret && ex.SecretID.Valid {
			dropSecrets = append(dropSecrets, uint64(ex.SecretID.Int64)) //nolint:gosec // valid id
			if err := auditSecret(domain.AuditSecretDelete, key); err != nil {
				return err
			}
		}
	}
	return s.deleteSecrets(ctx, q, a.WorkspaceID, dropSecrets)
}

// DeleteEnvironment deletes an environment and its secrets (editor).
func (s *Service) DeleteEnvironment(ctx context.Context, a domain.Actor, id uint64) error {
	if err := a.Require(domain.RoleEditor); err != nil {
		return err
	}
	return s.store.Tx(ctx, func(q *repository.Queries) error {
		ids, err := q.ListEnvironmentSecretIDs(ctx, repository.ListEnvironmentSecretIDsParams{EnvironmentID: id, WorkspaceID: a.WorkspaceID})
		if err != nil {
			return fmt.Errorf("list secrets: %w", err)
		}
		n, err := q.DeleteEnvironment(ctx, repository.DeleteEnvironmentParams{ID: id, WorkspaceID: a.WorkspaceID})
		if err := affected(n, err, "environment"); err != nil {
			return err
		}
		secretIDs := make([]uint64, 0, len(ids))
		for _, sid := range ids {
			if p := repository.IDPtr(sid); p != nil {
				secretIDs = append(secretIDs, *p)
			}
		}
		if len(secretIDs) > 0 {
			if err := s.audit(ctx, q, a, domain.AuditSecretDelete, "environment", id, map[string]any{"count": len(secretIDs)}); err != nil {
				return err
			}
		}
		return s.deleteSecrets(ctx, q, a.WorkspaceID, secretIDs)
	})
}

// EnvironmentValues returns an environment's plain variables and decrypted
// secrets. For the run pipeline only: secrets go to k6 as environment
// variables and must never be returned over HTTP or logged.
func (s *Service) EnvironmentValues(ctx context.Context, workspaceID, envID uint64) (vars, secretVals map[string]string, err error) {
	if _, err := s.store.GetEnvironment(ctx, repository.GetEnvironmentParams{ID: envID, WorkspaceID: workspaceID}); err != nil {
		return nil, nil, lookup(err, "environment")
	}
	rows, err := s.store.ListEnvironmentVariables(ctx, repository.ListEnvironmentVariablesParams{EnvironmentID: envID, WorkspaceID: workspaceID})
	if err != nil {
		return nil, nil, fmt.Errorf("list variables: %w", err)
	}
	vars, secretVals = map[string]string{}, map[string]string{}
	for _, r := range rows {
		if !r.IsSecret {
			vars[r.VarKey] = r.VarValue.String
			continue
		}
		if p := repository.IDPtr(r.SecretID); p != nil {
			val, err := s.revealSecret(ctx, s.store.Queries, workspaceID, *p)
			if err != nil {
				return nil, nil, err
			}
			secretVals[r.VarKey] = val
		}
	}
	return vars, secretVals, nil
}
