-- Users -----------------------------------------------------------------

-- name: GetUserBySub :one
SELECT * FROM users WHERE external_sub = ?;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = ?;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = ?;

-- name: CreateUser :execresult
INSERT INTO users (external_sub, email, name, is_admin) VALUES (?, ?, ?, ?);

-- name: UpdateUserProfile :exec
UPDATE users SET email = ?, name = ?, is_admin = ? WHERE id = ?;

-- Workspaces ------------------------------------------------------------

-- name: CreateWorkspace :execresult
INSERT INTO workspaces (name, created_by) VALUES (?, ?);

-- name: GetWorkspace :one
SELECT * FROM workspaces WHERE id = ?;

-- name: UpdateWorkspaceName :execrows
UPDATE workspaces SET name = ? WHERE id = ?;

-- name: ListWorkspacesForUser :many
SELECT w.id, w.name, w.created_by, w.created_at, w.updated_at, m.role
FROM workspaces w
JOIN workspace_members m ON m.workspace_id = w.id
WHERE m.user_id = ?
ORDER BY w.name, w.id;

-- Members ---------------------------------------------------------------

-- name: GetMembership :one
SELECT role FROM workspace_members WHERE workspace_id = ? AND user_id = ?;

-- name: ListMembers :many
SELECT u.id AS user_id, u.email, u.name, m.role, m.created_at
FROM workspace_members m
JOIN users u ON u.id = m.user_id
WHERE m.workspace_id = ?
ORDER BY u.email;

-- name: AddMember :exec
INSERT INTO workspace_members (workspace_id, user_id, role) VALUES (?, ?, ?);

-- name: UpdateMemberRole :execrows
UPDATE workspace_members SET role = ? WHERE workspace_id = ? AND user_id = ?;

-- name: RemoveMember :execrows
DELETE FROM workspace_members WHERE workspace_id = ? AND user_id = ?;

-- name: CountOwners :one
SELECT COUNT(*) FROM workspace_members WHERE workspace_id = ? AND role = 'owner';

-- name: LockWorkspace :one
-- Serializes changes that first look at everything in the workspace.
SELECT id FROM workspaces WHERE id = ? FOR UPDATE;
