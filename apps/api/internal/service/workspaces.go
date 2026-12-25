package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/williamthadd/api-auto-test/apps/api/internal/authn"
	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
)

// DevWorkspaceName is the workspace provisioned for the dev user.
const DevWorkspaceName = "Dev Workspace"

func toUser(u repository.User) domain.User {
	return domain.User{ID: u.ID, Email: u.Email, Name: u.Name, IsAdmin: u.IsAdmin, CreatedAt: u.CreatedAt}
}

// EnsureUser returns the user for an authenticated identity, creating it on
// first sight and syncing email, name and admin flag afterwards.
func (s *Service) EnsureUser(ctx context.Context, id authn.Identity) (domain.User, error) {
	if id.Subject == "" || id.Email == "" {
		return domain.User{}, domain.ErrUnauthenticated
	}
	u, err := s.store.GetUserBySub(ctx, id.Subject)
	if err == nil {
		if u.Email != id.Email || u.Name != id.Name || u.IsAdmin != id.IsAdmin {
			if err := s.store.UpdateUserProfile(ctx, repository.UpdateUserProfileParams{
				Email: id.Email, Name: id.Name, IsAdmin: id.IsAdmin, ID: u.ID,
			}); err != nil {
				if repository.IsDuplicateKey(err) {
					return domain.User{}, domain.Conflict("another account already uses %s", id.Email)
				}
				return domain.User{}, fmt.Errorf("update user: %w", err)
			}
			u.Email, u.Name, u.IsAdmin = id.Email, id.Name, id.IsAdmin
		}
		return toUser(u), nil
	}
	if !repository.IsNotFound(err) {
		return domain.User{}, fmt.Errorf("load user: %w", err)
	}
	res, err := s.store.CreateUser(ctx, repository.CreateUserParams{
		ExternalSub: id.Subject, Email: id.Email, Name: id.Name, IsAdmin: id.IsAdmin,
	})
	if err != nil {
		if repository.IsDuplicateKey(err) {
			// Concurrent first request for the same subject, or an email clash.
			if u, gerr := s.store.GetUserBySub(ctx, id.Subject); gerr == nil {
				return toUser(u), nil
			}
			return domain.User{}, domain.Conflict("another account already uses %s", id.Email)
		}
		return domain.User{}, fmt.Errorf("create user: %w", err)
	}
	newID, err := repository.LastInsertID(res)
	if err != nil {
		return domain.User{}, err
	}
	created, err := s.store.GetUserByID(ctx, newID)
	if err != nil {
		return domain.User{}, fmt.Errorf("reload user: %w", err)
	}
	return toUser(created), nil
}

// EnsureDevWorkspace gives the dev user a workspace if it has none.
func (s *Service) EnsureDevWorkspace(ctx context.Context, user domain.User) error {
	list, err := s.store.ListWorkspacesForUser(ctx, user.ID)
	if err != nil {
		return fmt.Errorf("list workspaces: %w", err)
	}
	if len(list) > 0 {
		return nil
	}
	_, err = s.CreateWorkspace(ctx, user, DevWorkspaceName, "")
	return err
}

// ListWorkspaces returns the workspaces user belongs to.
func (s *Service) ListWorkspaces(ctx context.Context, user domain.User) ([]domain.Workspace, error) {
	rows, err := s.store.ListWorkspacesForUser(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	out := make([]domain.Workspace, len(rows))
	for i, r := range rows {
		out[i] = domain.Workspace{ID: r.ID, Name: r.Name, Role: domain.Role(r.Role),
			Timestamps: domain.Timestamps{CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}}
	}
	return out, nil
}

// CreateWorkspace creates a workspace owned by user, with default quotas.
func (s *Service) CreateWorkspace(ctx context.Context, user domain.User, name, ip string) (domain.Workspace, error) {
	name = strings.TrimSpace(name)
	var v domain.Validator
	domain.ValidateName(&v, "name", name)
	if err := v.Err(); err != nil {
		return domain.Workspace{}, err
	}
	var wsID uint64
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		res, err := q.CreateWorkspace(ctx, repository.CreateWorkspaceParams{Name: name, CreatedBy: user.ID})
		if err != nil {
			return fmt.Errorf("create workspace: %w", err)
		}
		if wsID, err = repository.LastInsertID(res); err != nil {
			return err
		}
		if err := q.AddMember(ctx, repository.AddMemberParams{WorkspaceID: wsID, UserID: user.ID, Role: repository.WorkspaceMembersRoleOwner}); err != nil {
			return fmt.Errorf("add owner: %w", err)
		}
		if err := q.CreateQuota(ctx, wsID); err != nil {
			return fmt.Errorf("create quota: %w", err)
		}
		a := domain.Actor{UserID: user.ID, WorkspaceID: wsID, Role: domain.RoleOwner, IP: ip}
		return s.audit(ctx, q, a, domain.AuditWorkspaceCreate, "workspace", wsID, map[string]any{"name": name})
	})
	if err != nil {
		return domain.Workspace{}, err
	}
	return s.GetWorkspace(ctx, domain.Actor{UserID: user.ID, WorkspaceID: wsID, Role: domain.RoleOwner})
}

// ResolveActor checks that user is a member of workspaceID. Non-members get
// NotFound so workspace ids cannot be probed.
func (s *Service) ResolveActor(ctx context.Context, user domain.User, workspaceID uint64, ip string) (domain.Actor, error) {
	role, err := s.store.GetMembership(ctx, repository.GetMembershipParams{WorkspaceID: workspaceID, UserID: user.ID})
	if err != nil {
		return domain.Actor{}, lookup(err, "workspace")
	}
	return domain.Actor{UserID: user.ID, WorkspaceID: workspaceID, Role: domain.Role(role), IsAdmin: user.IsAdmin, IP: ip}, nil
}

// GetWorkspace returns the actor's workspace.
func (s *Service) GetWorkspace(ctx context.Context, a domain.Actor) (domain.Workspace, error) {
	w, err := s.store.GetWorkspace(ctx, a.WorkspaceID)
	if err != nil {
		return domain.Workspace{}, lookup(err, "workspace")
	}
	return domain.Workspace{ID: w.ID, Name: w.Name, Role: a.Role,
		Timestamps: domain.Timestamps{CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt}}, nil
}

// RenameWorkspace changes the workspace name (owner).
func (s *Service) RenameWorkspace(ctx context.Context, a domain.Actor, name string) (domain.Workspace, error) {
	if err := a.Require(domain.RoleOwner); err != nil {
		return domain.Workspace{}, err
	}
	name = strings.TrimSpace(name)
	var v domain.Validator
	domain.ValidateName(&v, "name", name)
	if err := v.Err(); err != nil {
		return domain.Workspace{}, err
	}
	if _, err := s.store.UpdateWorkspaceName(ctx, repository.UpdateWorkspaceNameParams{Name: name, ID: a.WorkspaceID}); err != nil {
		return domain.Workspace{}, fmt.Errorf("rename workspace: %w", err)
	}
	return s.GetWorkspace(ctx, a)
}

// --- members ---------------------------------------------------------------

// ListMembers lists the workspace members.
func (s *Service) ListMembers(ctx context.Context, a domain.Actor) ([]domain.Member, error) {
	rows, err := s.store.ListMembers(ctx, a.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list members: %w", err)
	}
	out := make([]domain.Member, len(rows))
	for i, r := range rows {
		out[i] = domain.Member{UserID: r.UserID, Email: r.Email, Name: r.Name, Role: domain.Role(r.Role), JoinedAt: r.CreatedAt}
	}
	return out, nil
}

// AddMember adds an existing user (by email) to the workspace (owner).
func (s *Service) AddMember(ctx context.Context, a domain.Actor, email string, role domain.Role) (domain.Member, error) {
	if err := a.Require(domain.RoleOwner); err != nil {
		return domain.Member{}, err
	}
	if !role.Valid() {
		return domain.Member{}, domain.Invalid("role", "must be owner, editor or viewer")
	}
	u, err := s.store.GetUserByEmail(ctx, strings.TrimSpace(email))
	if err != nil {
		if repository.IsNotFound(err) {
			return domain.Member{}, domain.Invalid("email", "no user with this email has signed in yet")
		}
		return domain.Member{}, fmt.Errorf("find user: %w", err)
	}
	err = s.store.Tx(ctx, func(q *repository.Queries) error {
		if err := q.AddMember(ctx, repository.AddMemberParams{WorkspaceID: a.WorkspaceID, UserID: u.ID, Role: repository.WorkspaceMembersRole(role)}); err != nil {
			if repository.IsDuplicateKey(err) {
				return domain.Conflict("%s is already a member", u.Email)
			}
			return fmt.Errorf("add member: %w", err)
		}
		return s.audit(ctx, q, a, domain.AuditMemberAdd, "user", u.ID, map[string]any{"role": role})
	})
	if err != nil {
		return domain.Member{}, err
	}
	return domain.Member{UserID: u.ID, Email: u.Email, Name: u.Name, Role: role}, nil
}

// UpdateMemberRole changes a member's role (owner). The last owner cannot be demoted.
func (s *Service) UpdateMemberRole(ctx context.Context, a domain.Actor, userID uint64, role domain.Role) error {
	if err := a.Require(domain.RoleOwner); err != nil {
		return err
	}
	if !role.Valid() {
		return domain.Invalid("role", "must be owner, editor or viewer")
	}
	return s.store.Tx(ctx, func(q *repository.Queries) error {
		if err := s.guardLastOwner(ctx, q, a.WorkspaceID, userID, role); err != nil {
			return err
		}
		n, err := q.UpdateMemberRole(ctx, repository.UpdateMemberRoleParams{Role: repository.WorkspaceMembersRole(role), WorkspaceID: a.WorkspaceID, UserID: userID})
		if err := affected(n, err, "member"); err != nil {
			return err
		}
		return s.audit(ctx, q, a, domain.AuditMemberUpdate, "user", userID, map[string]any{"role": role})
	})
}

// RemoveMember removes a member (owner), or lets a member leave.
func (s *Service) RemoveMember(ctx context.Context, a domain.Actor, userID uint64) error {
	if userID != a.UserID {
		if err := a.Require(domain.RoleOwner); err != nil {
			return err
		}
	}
	return s.store.Tx(ctx, func(q *repository.Queries) error {
		if err := s.guardLastOwner(ctx, q, a.WorkspaceID, userID, ""); err != nil {
			return err
		}
		n, err := q.RemoveMember(ctx, repository.RemoveMemberParams{WorkspaceID: a.WorkspaceID, UserID: userID})
		if err := affected(n, err, "member"); err != nil {
			return err
		}
		return s.audit(ctx, q, a, domain.AuditMemberRemove, "user", userID, nil)
	})
}

// guardLastOwner refuses to leave a workspace without owners. newRole "" means removal.
func (s *Service) guardLastOwner(ctx context.Context, q *repository.Queries, wsID, userID uint64, newRole domain.Role) error {
	current, err := q.GetMembership(ctx, repository.GetMembershipParams{WorkspaceID: wsID, UserID: userID})
	if err != nil {
		return lookup(err, "member")
	}
	if current != repository.WorkspaceMembersRoleOwner || newRole == domain.RoleOwner {
		return nil
	}
	owners, err := q.CountOwners(ctx, wsID)
	if err != nil {
		return fmt.Errorf("count owners: %w", err)
	}
	if owners <= 1 {
		return domain.Conflict("a workspace must keep at least one owner")
	}
	return nil
}

// --- quotas ----------------------------------------------------------------

// GetQuota returns the workspace quotas.
func (s *Service) GetQuota(ctx context.Context, a domain.Actor) (domain.Quota, error) {
	return s.getQuota(ctx, a.WorkspaceID)
}

func (s *Service) getQuota(ctx context.Context, wsID uint64) (domain.Quota, error) {
	q, err := s.store.GetQuota(ctx, wsID)
	if err != nil {
		return domain.Quota{}, lookup(err, "workspace")
	}
	return domain.Quota{MaxVUs: q.MaxVus, MaxDurationSec: q.MaxDurationSec, MaxConcurrentRuns: q.MaxConcurrentRuns,
		MaxRunsPerDay: q.MaxRunsPerDay, MaxFlowRunsPerDay: q.MaxFlowRunsPerDay}, nil
}

// AdminUpdateQuota changes a workspace's quotas. Admins need not be members.
func (s *Service) AdminUpdateQuota(ctx context.Context, admin domain.User, workspaceID uint64, quota domain.Quota, ip string) (domain.Quota, error) {
	if !admin.IsAdmin {
		return domain.Quota{}, domain.Forbidden("only administrators can change quotas")
	}
	if err := quota.Validate(); err != nil {
		return domain.Quota{}, err
	}
	before, err := s.getQuota(ctx, workspaceID)
	if err != nil {
		return domain.Quota{}, err
	}
	if quota.MaxFlowRunsPerDay == 0 {
		quota.MaxFlowRunsPerDay = before.MaxFlowRunsPerDay
	}
	a := domain.Actor{UserID: admin.ID, WorkspaceID: workspaceID, IsAdmin: true, IP: ip}
	err = s.store.Tx(ctx, func(q *repository.Queries) error {
		if _, err := q.UpdateQuota(ctx, repository.UpdateQuotaParams{
			MaxVus: quota.MaxVUs, MaxDurationSec: quota.MaxDurationSec, MaxConcurrentRuns: quota.MaxConcurrentRuns,
			MaxRunsPerDay: quota.MaxRunsPerDay, MaxFlowRunsPerDay: quota.MaxFlowRunsPerDay, WorkspaceID: workspaceID,
		}); err != nil {
			return fmt.Errorf("update quota: %w", err)
		}
		return s.audit(ctx, q, a, domain.AuditQuotaUpdate, "workspace", workspaceID, map[string]any{"before": before, "after": quota})
	})
	if err != nil {
		return domain.Quota{}, err
	}
	return quota, nil
}

// --- target allowlist ------------------------------------------------------

func toAllowlist(r repository.TargetAllowlist) domain.AllowlistEntry {
	e := domain.AllowlistEntry{ID: r.ID, Host: r.Host, VerifyMethod: string(r.VerifyMethod), VerifyToken: r.VerifyToken,
		Verified: r.VerifiedAt.Valid, CreatedAt: r.CreatedAt}
	if r.VerifiedAt.Valid {
		t := r.VerifiedAt.Time
		e.VerifiedAt = &t
	}
	return e
}

// ListAllowlist lists the workspace's target hosts.
func (s *Service) ListAllowlist(ctx context.Context, a domain.Actor) ([]domain.AllowlistEntry, error) {
	rows, err := s.store.ListAllowlist(ctx, a.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list allowlist: %w", err)
	}
	out := make([]domain.AllowlistEntry, len(rows))
	for i, r := range rows {
		out[i] = toAllowlist(r)
	}
	return out, nil
}

// AddAllowlistHost registers an (unverified) target host (editor).
func (s *Service) AddAllowlistHost(ctx context.Context, a domain.Actor, rawHost, method string) (domain.AllowlistEntry, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.AllowlistEntry{}, err
	}
	host, err := domain.NormalizeHost(rawHost)
	if err != nil {
		return domain.AllowlistEntry{}, err
	}
	if method == "" {
		method = domain.VerifyDNSTXT
	}
	if method != domain.VerifyDNSTXT && method != domain.VerifyHTTPFile {
		return domain.AllowlistEntry{}, domain.Invalid("verifyMethod", "must be dns_txt or http_file")
	}
	tok := make([]byte, 16)
	if _, err := rand.Read(tok); err != nil {
		return domain.AllowlistEntry{}, fmt.Errorf("verify token: %w", err)
	}
	var id uint64
	err = s.store.Tx(ctx, func(q *repository.Queries) error {
		res, err := q.CreateAllowlistEntry(ctx, repository.CreateAllowlistEntryParams{
			WorkspaceID: a.WorkspaceID, Host: host, VerifyMethod: repository.TargetAllowlistVerifyMethod(method), VerifyToken: hex.EncodeToString(tok),
		})
		if err != nil {
			if repository.IsDuplicateKey(err) {
				return domain.Conflict("%s is already on the allowlist", host)
			}
			return fmt.Errorf("add allowlist host: %w", err)
		}
		if id, err = repository.LastInsertID(res); err != nil {
			return err
		}
		return s.audit(ctx, q, a, domain.AuditAllowlistAdd, "allowlist", id, map[string]any{"host": host})
	})
	if err != nil {
		return domain.AllowlistEntry{}, err
	}
	row, err := s.store.GetAllowlistEntry(ctx, repository.GetAllowlistEntryParams{ID: id, WorkspaceID: a.WorkspaceID})
	if err != nil {
		return domain.AllowlistEntry{}, lookup(err, "allowlist entry")
	}
	return toAllowlist(row), nil
}

// RemoveAllowlistHost deletes an allowlist entry (editor).
func (s *Service) RemoveAllowlistHost(ctx context.Context, a domain.Actor, id uint64) error {
	if err := a.Require(domain.RoleEditor); err != nil {
		return err
	}
	return s.store.Tx(ctx, func(q *repository.Queries) error {
		row, err := q.GetAllowlistEntry(ctx, repository.GetAllowlistEntryParams{ID: id, WorkspaceID: a.WorkspaceID})
		if err != nil {
			return lookup(err, "allowlist entry")
		}
		n, err := q.DeleteAllowlistEntry(ctx, repository.DeleteAllowlistEntryParams{ID: id, WorkspaceID: a.WorkspaceID})
		if err := affected(n, err, "allowlist entry"); err != nil {
			return err
		}
		return s.audit(ctx, q, a, domain.AuditAllowlistRemove, "allowlist", id, map[string]any{"host": row.Host})
	})
}

// AdminVerifyAllowlistHost marks a host verified by an administrator.
// DNS TXT and HTTP-file verification arrive with the target guard (phase 2).
func (s *Service) AdminVerifyAllowlistHost(ctx context.Context, admin domain.User, workspaceID, id uint64, ip string) (domain.AllowlistEntry, error) {
	if !admin.IsAdmin {
		return domain.AllowlistEntry{}, domain.Forbidden("only administrators can verify hosts manually")
	}
	a := domain.Actor{UserID: admin.ID, WorkspaceID: workspaceID, IsAdmin: true, IP: ip}
	err := s.store.Tx(ctx, func(q *repository.Queries) error {
		row, err := q.GetAllowlistEntry(ctx, repository.GetAllowlistEntryParams{ID: id, WorkspaceID: workspaceID})
		if err != nil {
			return lookup(err, "allowlist entry")
		}
		n, err := q.MarkAllowlistVerified(ctx, repository.MarkAllowlistVerifiedParams{
			VerifyMethod: repository.TargetAllowlistVerifyMethodManualAdmin, ID: id, WorkspaceID: workspaceID,
		})
		if err := affected(n, err, "allowlist entry"); err != nil {
			return err
		}
		return s.audit(ctx, q, a, domain.AuditAllowlistVerify, "allowlist", id, map[string]any{"host": row.Host, "method": domain.VerifyManualAdmin})
	})
	if err != nil {
		return domain.AllowlistEntry{}, err
	}
	row, err := s.store.GetAllowlistEntry(ctx, repository.GetAllowlistEntryParams{ID: id, WorkspaceID: workspaceID})
	if err != nil {
		return domain.AllowlistEntry{}, lookup(err, "allowlist entry")
	}
	return toAllowlist(row), nil
}

// --- audit log ---------------------------------------------------------------

// ListAuditLogs pages through the workspace audit log, newest first (owner).
// before is an exclusive id cursor (0 = newest).
func (s *Service) ListAuditLogs(ctx context.Context, a domain.Actor, before uint64, limit int) ([]domain.AuditEntry, error) {
	if err := a.Require(domain.RoleOwner); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if before == 0 {
		before = ^uint64(0)
	}
	rows, err := s.store.ListAuditLogs(ctx, repository.ListAuditLogsParams{
		WorkspaceID: repository.SomeID(a.WorkspaceID), BeforeID: before, Limit: int32(limit), //nolint:gosec // bounded above
	})
	if err != nil {
		return nil, fmt.Errorf("list audit logs: %w", err)
	}
	out := make([]domain.AuditEntry, len(rows))
	for i, r := range rows {
		e := domain.AuditEntry{ID: r.ID, UserID: repository.IDPtr(r.UserID), Action: r.Action,
			EntityType: r.EntityType.String, EntityID: r.EntityID.String, IP: r.Ip.String, CreatedAt: r.CreatedAt}
		if r.Meta.Valid() {
			_ = json.Unmarshal(r.Meta, &e.Meta)
		}
		out[i] = e
	}
	return out, nil
}
