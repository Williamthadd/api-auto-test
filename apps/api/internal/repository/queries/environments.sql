-- name: ListEnvironments :many
SELECT * FROM environments WHERE workspace_id = ? ORDER BY name, id;

-- name: GetEnvironment :one
SELECT * FROM environments WHERE id = ? AND workspace_id = ?;

-- name: CreateEnvironment :execresult
INSERT INTO environments (workspace_id, name) VALUES (?, ?);

-- name: UpdateEnvironment :execrows
-- Also bumps updated_at when only variables changed.
UPDATE environments SET name = ?, updated_at = CURRENT_TIMESTAMP(3) WHERE id = ? AND workspace_id = ?;

-- name: DeleteEnvironment :execrows
DELETE FROM environments WHERE id = ? AND workspace_id = ?;

-- name: ListEnvironmentVariables :many
SELECT v.* FROM environment_variables v
JOIN environments e ON e.id = v.environment_id
WHERE v.environment_id = ? AND e.workspace_id = ?
ORDER BY v.var_key;

-- name: ListWorkspaceEnvironmentVariables :many
SELECT v.* FROM environment_variables v
JOIN environments e ON e.id = v.environment_id
WHERE e.workspace_id = ?
ORDER BY v.environment_id, v.var_key;

-- name: InsertEnvironmentVariable :exec
INSERT INTO environment_variables (environment_id, var_key, var_value, is_secret, secret_id)
VALUES (?, ?, ?, ?, ?);

-- name: UpdateEnvironmentVariable :exec
UPDATE environment_variables SET var_value = ?, is_secret = ?, secret_id = ? WHERE id = ? AND environment_id = ?;

-- name: DeleteEnvironmentVariable :exec
DELETE FROM environment_variables WHERE id = ? AND environment_id = ?;

-- name: ListEnvironmentSecretIDs :many
SELECT v.secret_id FROM environment_variables v
JOIN environments e ON e.id = v.environment_id
WHERE v.environment_id = ? AND e.workspace_id = ? AND v.secret_id IS NOT NULL;
