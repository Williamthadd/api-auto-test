-- name: ListDatasets :many
SELECT * FROM datasets WHERE workspace_id = ? ORDER BY name, id;

-- name: GetDataset :one
SELECT * FROM datasets WHERE id = ? AND workspace_id = ?;

-- name: CreateDataset :execresult
INSERT INTO datasets (workspace_id, name, format, row_count, column_names, size_bytes, sha256, created_by)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: DeleteDataset :execrows
DELETE FROM datasets WHERE id = ? AND workspace_id = ?;

-- name: CreateDatasetContent :exec
INSERT INTO dataset_contents (dataset_id, ciphertext, nonce, key_version) VALUES (?, ?, ?, ?);

-- name: GetDatasetContent :one
SELECT dc.ciphertext, dc.nonce, dc.key_version FROM dataset_contents dc
JOIN datasets d ON d.id = dc.dataset_id
WHERE dc.dataset_id = ? AND d.workspace_id = ?;

-- name: ListDatasetContentsNeedingRotation :many
SELECT dc.dataset_id, d.workspace_id, dc.ciphertext, dc.nonce, dc.key_version
FROM dataset_contents dc
JOIN datasets d ON d.id = dc.dataset_id
WHERE dc.key_version <> sqlc.arg('current_version') AND dc.dataset_id > sqlc.arg('after_id')
ORDER BY dc.dataset_id
LIMIT ?;

-- name: UpdateDatasetContent :execrows
UPDATE dataset_contents SET ciphertext = ?, nonce = ?, key_version = ? WHERE dataset_id = ?;
