-- name: ListAuthProfiles :many
SELECT * FROM auth_profiles WHERE workspace_id = ? ORDER BY name, id;

-- name: GetAuthProfile :one
SELECT * FROM auth_profiles WHERE id = ? AND workspace_id = ?;

-- name: CreateAuthProfile :execresult
INSERT INTO auth_profiles (workspace_id, name, type, config) VALUES (?, ?, ?, ?);

-- name: UpdateAuthProfile :execrows
UPDATE auth_profiles SET name = ?, type = ?, config = ? WHERE id = ? AND workspace_id = ?;

-- name: DeleteAuthProfile :execrows
DELETE FROM auth_profiles WHERE id = ? AND workspace_id = ?;

-- name: ListAuthProfileSecrets :many
SELECT s.auth_profile_id, s.secret_key, s.secret_id FROM auth_profile_secrets s
JOIN auth_profiles p ON p.id = s.auth_profile_id
WHERE s.auth_profile_id = ? AND p.workspace_id = ?
ORDER BY s.secret_key;

-- name: ListWorkspaceAuthProfileSecretKeys :many
SELECT s.auth_profile_id, s.secret_key FROM auth_profile_secrets s
JOIN auth_profiles p ON p.id = s.auth_profile_id
WHERE p.workspace_id = ?
ORDER BY s.auth_profile_id, s.secret_key;

-- name: InsertAuthProfileSecret :exec
INSERT INTO auth_profile_secrets (auth_profile_id, secret_key, secret_id) VALUES (?, ?, ?);

-- name: DeleteAuthProfileSecret :exec
DELETE FROM auth_profile_secrets WHERE auth_profile_id = ? AND secret_key = ?;

-- name: CountAuthProfileUsage :one
SELECT
  (SELECT COUNT(*) FROM collections c WHERE c.auth_profile_id = sqlc.arg('id') AND c.workspace_id = sqlc.arg('workspace_id')) AS collections,
  (SELECT COUNT(*) FROM requests r JOIN collections rc ON rc.id = r.collection_id
     WHERE r.auth_profile_id = sqlc.arg('id') AND rc.workspace_id = sqlc.arg('workspace_id')) AS requests;
