package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
)

func toAuthProfile(p repository.AuthProfile, keys []string) domain.AuthProfile {
	out := domain.AuthProfile{ID: p.ID, Name: p.Name, Type: domain.AuthType(p.Type), Config: p.Config,
		Secrets:    make(map[string]domain.SecretState, len(keys)),
		Timestamps: domain.Timestamps{CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}}
	for _, k := range keys {
		out.Secrets[k] = domain.SecretState{HasValue: true}
	}
	return out
}

// ListAuthProfiles returns all profiles with secret presence (never values).
func (s *Service) ListAuthProfiles(ctx context.Context, a domain.Actor) ([]domain.AuthProfile, error) {
	rows, err := s.store.ListAuthProfiles(ctx, a.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list auth profiles: %w", err)
	}
	keys, err := s.store.ListWorkspaceAuthProfileSecretKeys(ctx, a.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list auth profile secrets: %w", err)
	}
	byProfile := map[uint64][]string{}
	for _, k := range keys {
		byProfile[k.AuthProfileID] = append(byProfile[k.AuthProfileID], k.SecretKey)
	}
	out := make([]domain.AuthProfile, len(rows))
	for i, r := range rows {
		out[i] = toAuthProfile(r, byProfile[r.ID])
	}
	return out, nil
}

// GetAuthProfile returns one profile (secret values omitted).
func (s *Service) GetAuthProfile(ctx context.Context, a domain.Actor, id uint64) (domain.AuthProfile, error) {
	p, err := s.store.GetAuthProfile(ctx, repository.GetAuthProfileParams{ID: id, WorkspaceID: a.WorkspaceID})
	if err != nil {
		return domain.AuthProfile{}, lookup(err, "auth profile")
	}
	rows, err := s.store.ListAuthProfileSecrets(ctx, repository.ListAuthProfileSecretsParams{AuthProfileID: id, WorkspaceID: a.WorkspaceID})
	if err != nil {
		return domain.AuthProfile{}, fmt.Errorf("list auth profile secrets: %w", err)
	}
	keys := make([]string, len(rows))
	for i, r := range rows {
		keys[i] = r.SecretKey
	}
	return toAuthProfile(p, keys), nil
}

func prepareAuthProfile(in *domain.AuthProfileInput) error {
	in.Name = strings.TrimSpace(in.Name)
	var v domain.Validator
	domain.ValidateName(&v, "name", in.Name)
	if err := v.Err(); err != nil {
		return err
	}
	cfg, err := domain.NormalizeAuthConfig(in.Type, in.Config)
	if err != nil {
		return err
	}
	in.Config = cfg
	return nil
}

// CreateAuthProfile creates a profile and stores its secrets encrypted (editor).
func (s *Service) CreateAuthProfile(ctx context.Context, a domain.Actor, in domain.AuthProfileInput) (domain.AuthProfile, error) {
	return s.saveAuthProfile(ctx, a, 0, in)
}

// UpdateAuthProfile replaces a profile (editor). Secrets: string = set,
// null = delete, absent = keep. Secrets not valid for a new type are removed.
func (s *Service) UpdateAuthProfile(ctx context.Context, a domain.Actor, id uint64, in domain.AuthProfileInput) (domain.AuthProfile, error) {
	if id == 0 {
		return domain.AuthProfile{}, domain.NotFound("auth profile")
	}
	return s.saveAuthProfile(ctx, a, id, in)
}

func (s *Service) saveAuthProfile(ctx context.Context, a domain.Actor, id uint64, in domain.AuthProfileInput) (domain.AuthProfile, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.AuthProfile{}, err
	}
	if err := prepareAuthProfile(&in); err != nil {
		return domain.AuthProfile{}, err
	}
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		stored := map[string]uint64{}
		if id != 0 {
			rows, err := q.ListAuthProfileSecrets(ctx, repository.ListAuthProfileSecretsParams{AuthProfileID: id, WorkspaceID: a.WorkspaceID})
			if err != nil {
				return fmt.Errorf("list auth profile secrets: %w", err)
			}
			for _, r := range rows {
				stored[r.SecretKey] = r.SecretID
			}
		}
		existingKeys := make([]string, 0, len(stored))
		for k := range stored {
			existingKeys = append(existingKeys, k)
		}
		drop, err := domain.ValidateAuthSecrets(in.Type, in.Secrets, existingKeys)
		if err != nil {
			return err
		}

		if id == 0 {
			res, err := q.CreateAuthProfile(ctx, repository.CreateAuthProfileParams{
				WorkspaceID: a.WorkspaceID, Name: in.Name, Type: repository.AuthProfilesType(in.Type), Config: in.Config,
			})
			if err != nil {
				return uniqueName(err, "auth profile", in.Name)
			}
			if id, err = repository.LastInsertID(res); err != nil {
				return err
			}
		} else {
			n, err := q.UpdateAuthProfile(ctx, repository.UpdateAuthProfileParams{
				Name: in.Name, Type: repository.AuthProfilesType(in.Type), Config: in.Config, ID: id, WorkspaceID: a.WorkspaceID,
			})
			if err != nil {
				return uniqueName(err, "auth profile", in.Name)
			}
			if err := affected(n, nil, "auth profile"); err != nil {
				return err
			}
		}

		changes := make(map[string]*string, len(in.Secrets)+len(drop))
		for k, v := range in.Secrets {
			changes[k] = v
		}
		for _, k := range drop {
			changes[k] = nil
		}
		keys := make([]string, 0, len(changes))
		for k := range changes {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if err := s.applyAuthSecret(ctx, q, a, id, k, changes[k], stored); err != nil {
				return err
			}
		}
		return s.audit(ctx, q, a, domain.AuditAuthProfileWrite, "auth_profile", id, map[string]any{"name": in.Name, "type": in.Type})
	})
	if err != nil {
		return domain.AuthProfile{}, err
	}
	return s.GetAuthProfile(ctx, a, id)
}

func (s *Service) applyAuthSecret(ctx context.Context, q *repository.Queries, a domain.Actor, profileID uint64, key string, val *string, stored map[string]uint64) error {
	secretID, exists := stored[key]
	meta := map[string]any{"key": key}
	switch {
	case val == nil && !exists:
		return nil
	case val == nil:
		if err := q.DeleteAuthProfileSecret(ctx, repository.DeleteAuthProfileSecretParams{AuthProfileID: profileID, SecretKey: key}); err != nil {
			return fmt.Errorf("unlink secret: %w", err)
		}
		if err := s.deleteSecrets(ctx, q, a.WorkspaceID, []uint64{secretID}); err != nil {
			return err
		}
		return s.audit(ctx, q, a, domain.AuditSecretDelete, "auth_profile", profileID, meta)
	case exists:
		if err := s.updateSecret(ctx, q, a.WorkspaceID, secretID, *val); err != nil {
			return err
		}
		return s.audit(ctx, q, a, domain.AuditSecretUpdate, "auth_profile", profileID, meta)
	default:
		sid, err := s.createSecret(ctx, q, a.WorkspaceID, *val)
		if err != nil {
			return err
		}
		if err := q.InsertAuthProfileSecret(ctx, repository.InsertAuthProfileSecretParams{AuthProfileID: profileID, SecretKey: key, SecretID: sid}); err != nil {
			return fmt.Errorf("link secret: %w", err)
		}
		return s.audit(ctx, q, a, domain.AuditSecretCreate, "auth_profile", profileID, meta)
	}
}

// DeleteAuthProfile deletes a profile and its secrets (editor). Profiles still
// referenced by collections or requests cannot be deleted: silently dropping
// auth from a load test would send unauthenticated traffic.
func (s *Service) DeleteAuthProfile(ctx context.Context, a domain.Actor, id uint64) error {
	if err := a.Require(domain.RoleEditor); err != nil {
		return err
	}
	return s.store.Tx(ctx, func(q *repository.Queries) error {
		usage, err := q.CountAuthProfileUsage(ctx, repository.CountAuthProfileUsageParams{ID: repository.SomeID(id), WorkspaceID: a.WorkspaceID})
		if err != nil {
			return fmt.Errorf("count usage: %w", err)
		}
		if usage.Collections+usage.Requests > 0 {
			return domain.Conflict("auth profile is used by %d collection(s) and %d request(s); reassign them first", usage.Collections, usage.Requests)
		}
		rows, err := q.ListAuthProfileSecrets(ctx, repository.ListAuthProfileSecretsParams{AuthProfileID: id, WorkspaceID: a.WorkspaceID})
		if err != nil {
			return fmt.Errorf("list secrets: %w", err)
		}
		n, err := q.DeleteAuthProfile(ctx, repository.DeleteAuthProfileParams{ID: id, WorkspaceID: a.WorkspaceID})
		if err := affected(n, err, "auth profile"); err != nil {
			return err
		}
		ids := make([]uint64, len(rows))
		for i, r := range rows {
			ids[i] = r.SecretID
		}
		if err := s.deleteSecrets(ctx, q, a.WorkspaceID, ids); err != nil {
			return err
		}
		return s.audit(ctx, q, a, domain.AuditAuthProfileDelete, "auth_profile", id, map[string]any{"secrets": len(ids)})
	})
}

// AuthProfileSecretValues decrypts a profile's secrets for the run pipeline.
// Never return the result over HTTP or log it.
func (s *Service) AuthProfileSecretValues(ctx context.Context, workspaceID, profileID uint64) (map[string]string, error) {
	rows, err := s.store.ListAuthProfileSecrets(ctx, repository.ListAuthProfileSecretsParams{AuthProfileID: profileID, WorkspaceID: workspaceID})
	if err != nil {
		return nil, fmt.Errorf("list secrets: %w", err)
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		val, err := s.revealSecret(ctx, s.store.Queries, workspaceID, r.SecretID)
		if err != nil {
			return nil, err
		}
		out[r.SecretKey] = val
	}
	return out, nil
}
