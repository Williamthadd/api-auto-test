package domain

import (
	"time"
)

// Role is a workspace membership role.
type Role string

// Roles, from most to least privileged.
const (
	RoleOwner  Role = "owner"
	RoleEditor Role = "editor"
	RoleViewer Role = "viewer"
)

func (r Role) rank() int {
	switch r {
	case RoleOwner:
		return 3
	case RoleEditor:
		return 2
	case RoleViewer:
		return 1
	}
	return 0
}

// Valid reports whether r is a known role.
func (r Role) Valid() bool { return r.rank() > 0 }

// AtLeast reports whether r grants at least the privileges of min.
func (r Role) AtLeast(min Role) bool { return r.rank() >= min.rank() && min.rank() > 0 }

// Actor is the authenticated user acting within one workspace.
type Actor struct {
	UserID      uint64
	WorkspaceID uint64
	Role        Role
	IsAdmin     bool
	IP          string
}

// Require returns a ForbiddenError unless the actor's role is at least min.
func (a Actor) Require(min Role) error {
	if a.Role.AtLeast(min) {
		return nil
	}
	return Forbidden("this action requires the %s role", min)
}

// User is an application user.
type User struct {
	ID        uint64    `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	IsAdmin   bool      `json:"isAdmin"`
	CreatedAt time.Time `json:"createdAt"`
}

// Workspace is a workspace as seen by one member.
type Workspace struct {
	ID   uint64 `json:"id"`
	Name string `json:"name"`
	Role Role   `json:"role"`
	Timestamps
}

// Member is a workspace member.
type Member struct {
	UserID   uint64    `json:"userId"`
	Email    string    `json:"email"`
	Name     string    `json:"name"`
	Role     Role      `json:"role"`
	JoinedAt time.Time `json:"joinedAt"`
}

// Quota holds a workspace's anti-abuse limits, enforced at run creation.
type Quota struct {
	MaxVUs            uint32 `json:"maxVus"`
	MaxDurationSec    uint32 `json:"maxDurationSec"`
	MaxConcurrentRuns uint8  `json:"maxConcurrentRuns"`
	MaxRunsPerDay     uint32 `json:"maxRunsPerDay"`
	// MaxFlowRunsPerDay limits automation flow runs, which are not counted in
	// MaxRunsPerDay. Zero in an update keeps the current value.
	MaxFlowRunsPerDay uint32 `json:"maxFlowRunsPerDay"`
}

// Validate checks quota bounds.
func (q Quota) Validate() error {
	var v Validator
	v.Check(q.MaxVUs >= 1 && q.MaxVUs <= 100_000, "maxVus", "must be between 1 and 100000")
	v.Check(q.MaxDurationSec >= 1 && q.MaxDurationSec <= MaxLoadDurationSec, "maxDurationSec", "must be between 1 and 604800 (7 days)")
	v.Check(q.MaxConcurrentRuns >= 1 && q.MaxConcurrentRuns <= 50, "maxConcurrentRuns", "must be between 1 and 50")
	v.Check(q.MaxRunsPerDay >= 1 && q.MaxRunsPerDay <= 100_000, "maxRunsPerDay", "must be between 1 and 100000")
	v.Check(q.MaxFlowRunsPerDay <= 100_000, "maxFlowRunsPerDay", "must be between 1 and 100000")
	return v.Err()
}

// AuditEntry is one audit log row. Meta never contains secret values.
type AuditEntry struct {
	ID         uint64         `json:"id"`
	UserID     *uint64        `json:"userId"`
	Action     string         `json:"action"`
	EntityType string         `json:"entityType,omitempty"`
	EntityID   string         `json:"entityId,omitempty"`
	Meta       map[string]any `json:"meta,omitempty"`
	IP         string         `json:"ip,omitempty"`
	CreatedAt  time.Time      `json:"createdAt"`
}

// Audit actions.
const (
	AuditSecretCreate      = "secret.create"
	AuditSecretUpdate      = "secret.update"
	AuditSecretDelete      = "secret.delete"
	AuditAllowlistAdd      = "allowlist.add"
	AuditAllowlistRemove   = "allowlist.remove"
	AuditAllowlistVerify   = "allowlist.verify"
	AuditQuotaUpdate       = "quota.update"
	AuditMemberAdd         = "member.add"
	AuditMemberUpdate      = "member.update"
	AuditMemberRemove      = "member.remove"
	AuditWorkspaceCreate   = "workspace.create"
	AuditAuthProfileWrite  = "auth_profile.write"
	AuditAuthProfileDelete = "auth_profile.delete"
	AuditDatasetUpload     = "dataset.upload"
	AuditDatasetDelete     = "dataset.delete"
	// Changes made by an AI through the MCP server.
	AuditMCPCollectionCreate = "mcp.collection.create"
	AuditMCPRequestCreate    = "mcp.request.create"
	AuditMCPRequestUpdate    = "mcp.request.update"
	AuditMCPRequestDelete    = "mcp.request.delete"
	AuditMCPFlowCreate       = "mcp.flow.create"
	AuditMCPFlowUpdate       = "mcp.flow.update"
	AuditAIConnectionSave    = "ai.connection.save"
	AuditAIConnectionDelete  = "ai.connection.delete"
)
