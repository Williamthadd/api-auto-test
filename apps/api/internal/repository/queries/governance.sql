-- Quotas ----------------------------------------------------------------

-- name: CreateQuota :exec
INSERT INTO workspace_quotas (workspace_id) VALUES (?);

-- name: GetQuota :one
SELECT * FROM workspace_quotas WHERE workspace_id = ?;

-- name: UpdateQuota :execrows
UPDATE workspace_quotas
SET max_vus = ?, max_duration_sec = ?, max_concurrent_runs = ?, max_runs_per_day = ?, max_flow_runs_per_day = ?
WHERE workspace_id = ?;

-- Target allowlist --------------------------------------------------------

-- name: ListAllowlist :many
SELECT * FROM target_allowlist WHERE workspace_id = ? ORDER BY host;

-- name: GetAllowlistEntry :one
SELECT * FROM target_allowlist WHERE id = ? AND workspace_id = ?;

-- name: CreateAllowlistEntry :execresult
INSERT INTO target_allowlist (workspace_id, host, verify_method, verify_token) VALUES (?, ?, ?, ?);

-- name: MarkAllowlistVerified :execrows
UPDATE target_allowlist SET verify_method = ?, verified_at = CURRENT_TIMESTAMP(3)
WHERE id = ? AND workspace_id = ?;

-- name: DeleteAllowlistEntry :execrows
DELETE FROM target_allowlist WHERE id = ? AND workspace_id = ?;

-- Audit log -------------------------------------------------------------

-- name: InsertAuditLog :exec
INSERT INTO audit_logs (workspace_id, user_id, action, entity_type, entity_id, meta, ip)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: ListAuditLogs :many
SELECT * FROM audit_logs
WHERE workspace_id = sqlc.arg('workspace_id') AND id < sqlc.arg('before_id')
ORDER BY id DESC
LIMIT ?;

-- name: GetQuotaForUpdate :one
-- Locks the quota row so concurrent run starts in one workspace serialize.
SELECT * FROM workspace_quotas WHERE workspace_id = ? FOR UPDATE;

-- name: ListVerifiedAllowlistHosts :many
SELECT host FROM target_allowlist WHERE workspace_id = ? AND verified_at IS NOT NULL ORDER BY host;

-- name: GetVerifiedAllowlistEntry :one
SELECT * FROM target_allowlist WHERE workspace_id = ? AND host = ? AND verified_at IS NOT NULL;
