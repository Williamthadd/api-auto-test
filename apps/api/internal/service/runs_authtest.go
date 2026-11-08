package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
)

// AuditAuthProfileTest records that an editor made the worker call a profile's
// token or login endpoint with the stored credentials.
const AuditAuthProfileTest = "auth_profile.test"

// namedAuthError adds the profile name to a policy refusal so the user can see
// which profile's token or login URL was blocked.
func namedAuthError(profile string, err error) error {
	var pe *domain.PolicyError
	if errors.As(err, &pe) {
		return &domain.PolicyError{Code: pe.Code, Message: fmt.Sprintf("auth profile %q: %s", profile, pe.Message)}
	}
	return err
}

// TestAuthProfile makes the engine acquire the profile's credential once (an
// OAuth2 token or a login) and returns the exchange with every secret masked.
// It needs the same guards as a run: the token/login URL goes through the
// target guard and the allowlist, and the call is audited.
func (s *Service) TestAuthProfile(ctx context.Context, a domain.Actor, profileID uint64, envID *uint64) (domain.DebugResult, error) {
	if err := s.runsReady(); err != nil {
		return domain.DebugResult{}, err
	}
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.DebugResult{}, err
	}
	p, err := s.GetAuthProfile(ctx, a, profileID)
	if err != nil {
		return domain.DebugResult{}, err
	}
	urls := p.AuthURLs()
	if len(urls) == 0 {
		return domain.DebugResult{}, domain.Invalid("profile",
			"auth type %s uses static credentials, so there is nothing to acquire; use Send on a request to try it", p.Type)
	}
	envSnap, vars, err := s.environmentSnapshot(ctx, a, envID)
	if err != nil {
		return domain.DebugResult{}, err
	}
	var host string
	for _, u := range urls {
		h, err := s.checkTarget(ctx, s.store.Queries, a, u, vars)
		if err != nil {
			return domain.DebugResult{}, namedAuthError(p.Name, err)
		}
		host = h
	}
	spec := domain.RequestSpec{
		Name: "Test auth: " + p.Name, Protocol: domain.ProtocolREST, Method: "GET", URL: urls[0],
		QueryParams: []domain.KV{}, Headers: []domain.KV{}, Cookies: []domain.KV{}, Form: []domain.FormField{}, Checks: []domain.Check{},
		BodyType: domain.BodyNone, Settings: domain.DefaultRequestSettings(), AuthMode: domain.AuthModeNone,
	}
	snap := domain.RunRequestSnapshot{
		Request: spec, Auth: authSnapshot(p), Environment: envSnap, TargetHost: host, AuthTest: true,
	}
	return s.runDebug(ctx, a, snap, envID, func(q *repository.Queries) error {
		return s.audit(ctx, q, a, AuditAuthProfileTest, "auth_profile", p.ID, map[string]any{"type": string(p.Type), "targetHost": host})
	})
}
