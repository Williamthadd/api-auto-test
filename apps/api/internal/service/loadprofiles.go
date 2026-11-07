package service

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
)

func toLoadProfile(p repository.LoadProfile) (domain.LoadProfile, error) {
	out := domain.LoadProfile{ID: p.ID, LoadProfileSpec: domain.LoadProfileSpec{Name: p.Name, Kind: domain.LoadKind(p.Kind)},
		Timestamps: domain.Timestamps{CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}}
	if err := json.Unmarshal(p.Spec, &out.Spec); err != nil {
		return domain.LoadProfile{}, fmt.Errorf("decode load spec %d: %w", p.ID, err)
	}
	if err := json.Unmarshal(p.Thresholds, &out.Thresholds); err != nil {
		return domain.LoadProfile{}, fmt.Errorf("decode thresholds %d: %w", p.ID, err)
	}
	if out.Thresholds == nil {
		out.Thresholds = []domain.Threshold{}
	}
	return out, nil
}

// ListLoadProfiles returns the workspace's load profiles.
func (s *Service) ListLoadProfiles(ctx context.Context, a domain.Actor) ([]domain.LoadProfile, error) {
	rows, err := s.store.ListLoadProfiles(ctx, a.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list load profiles: %w", err)
	}
	out := make([]domain.LoadProfile, 0, len(rows))
	for _, r := range rows {
		p, err := toLoadProfile(r)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// GetLoadProfile returns one load profile.
func (s *Service) GetLoadProfile(ctx context.Context, a domain.Actor, id uint64) (domain.LoadProfile, error) {
	row, err := s.store.GetLoadProfile(ctx, repository.GetLoadProfileParams{ID: id, WorkspaceID: a.WorkspaceID})
	if err != nil {
		return domain.LoadProfile{}, lookup(err, "load profile")
	}
	return toLoadProfile(row)
}

func encodeLoadProfile(p *domain.LoadProfileSpec) (spec, thresholds json.RawMessage, err error) {
	p.Normalize()
	if err := p.Validate(); err != nil {
		return nil, nil, err
	}
	if spec, err = domain.MarshalSpec(p.Spec); err != nil {
		return nil, nil, fmt.Errorf("encode load spec: %w", err)
	}
	if thresholds, err = domain.MarshalThresholds(p.Thresholds); err != nil {
		return nil, nil, fmt.Errorf("encode thresholds: %w", err)
	}
	return spec, thresholds, nil
}

// CreateLoadProfile creates a load profile (editor).
func (s *Service) CreateLoadProfile(ctx context.Context, a domain.Actor, p domain.LoadProfileSpec) (domain.LoadProfile, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.LoadProfile{}, err
	}
	spec, th, err := encodeLoadProfile(&p)
	if err != nil {
		return domain.LoadProfile{}, err
	}
	res, err := s.store.CreateLoadProfile(ctx, repository.CreateLoadProfileParams{
		WorkspaceID: a.WorkspaceID, Name: p.Name, Kind: repository.LoadProfilesKind(p.Kind), Spec: spec, Thresholds: th,
	})
	if err != nil {
		return domain.LoadProfile{}, uniqueName(err, "load profile", p.Name)
	}
	id, err := repository.LastInsertID(res)
	if err != nil {
		return domain.LoadProfile{}, err
	}
	return s.GetLoadProfile(ctx, a, id)
}

// UpdateLoadProfile replaces a load profile (editor).
func (s *Service) UpdateLoadProfile(ctx context.Context, a domain.Actor, id uint64, p domain.LoadProfileSpec) (domain.LoadProfile, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.LoadProfile{}, err
	}
	spec, th, err := encodeLoadProfile(&p)
	if err != nil {
		return domain.LoadProfile{}, err
	}
	n, err := s.store.UpdateLoadProfile(ctx, repository.UpdateLoadProfileParams{
		Name: p.Name, Kind: repository.LoadProfilesKind(p.Kind), Spec: spec, Thresholds: th, ID: id, WorkspaceID: a.WorkspaceID,
	})
	if err != nil {
		return domain.LoadProfile{}, uniqueName(err, "load profile", p.Name)
	}
	if err := affected(n, nil, "load profile"); err != nil {
		return domain.LoadProfile{}, err
	}
	return s.GetLoadProfile(ctx, a, id)
}

// DeleteLoadProfile deletes a load profile (editor). Runs keep their snapshots.
func (s *Service) DeleteLoadProfile(ctx context.Context, a domain.Actor, id uint64) error {
	if err := a.Require(domain.RoleEditor); err != nil {
		return err
	}
	n, err := s.store.DeleteLoadProfile(ctx, repository.DeleteLoadProfileParams{ID: id, WorkspaceID: a.WorkspaceID})
	return affected(n, err, "load profile")
}
