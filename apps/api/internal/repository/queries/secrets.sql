-- name: CreateSecret :execresult
INSERT INTO secrets (workspace_id, ciphertext, nonce, key_version) VALUES (?, ?, ?, ?);

-- name: GetSecret :one
SELECT * FROM secrets WHERE id = ? AND workspace_id = ?;

-- name: UpdateSecret :execrows
UPDATE secrets SET ciphertext = ?, nonce = ?, key_version = ? WHERE id = ? AND workspace_id = ?;

-- name: DeleteSecrets :execrows
DELETE FROM secrets WHERE workspace_id = ? AND id IN (sqlc.slice('ids'));

-- name: ListSecretsNeedingRotation :many
SELECT id, workspace_id, ciphertext, nonce, key_version FROM secrets
WHERE key_version <> sqlc.arg('current_version') AND id > sqlc.arg('after_id')
ORDER BY id
LIMIT ?;

-- name: CountSecretsByKeyVersion :many
SELECT key_version, COUNT(*) AS n FROM secrets GROUP BY key_version ORDER BY key_version;
