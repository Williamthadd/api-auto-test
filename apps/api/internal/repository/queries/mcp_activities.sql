-- name: InsertMCPActivity :execlastid
INSERT INTO mcp_activities (workspace_id, user_id, tool, action, summary, client)
VALUES (?, ?, ?, ?, ?, ?);

-- name: FinishMCPActivity :execrows
UPDATE mcp_activities
SET status = ?, summary = ?, detail = ?, duration_ms = ?
WHERE id = ? AND workspace_id = ? AND status = 'started';

-- name: ListMCPActivities :many
-- Without detail, which can be large.
SELECT id, user_id, tool, action, status, summary, client, duration_ms, created_at
FROM mcp_activities
WHERE workspace_id = sqlc.arg('workspace_id')
  AND action IN (sqlc.slice('actions'))
  AND status IN (sqlc.slice('statuses'))
ORDER BY id DESC
LIMIT ? OFFSET ?;

-- name: CountMCPActivities :one
SELECT COUNT(*) FROM mcp_activities
WHERE workspace_id = sqlc.arg('workspace_id')
  AND action IN (sqlc.slice('actions'))
  AND status IN (sqlc.slice('statuses'));

-- name: GetMCPActivity :one
SELECT * FROM mcp_activities WHERE id = ? AND workspace_id = ?;
