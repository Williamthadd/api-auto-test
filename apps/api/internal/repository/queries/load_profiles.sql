-- name: ListLoadProfiles :many
SELECT * FROM load_profiles WHERE workspace_id = ? ORDER BY name, id;

-- name: GetLoadProfile :one
SELECT * FROM load_profiles WHERE id = ? AND workspace_id = ?;

-- name: CreateLoadProfile :execresult
INSERT INTO load_profiles (workspace_id, name, kind, spec, thresholds) VALUES (?, ?, ?, ?, ?);

-- name: UpdateLoadProfile :execrows
UPDATE load_profiles SET name = ?, kind = ?, spec = ?, thresholds = ? WHERE id = ? AND workspace_id = ?;

-- name: DeleteLoadProfile :execrows
DELETE FROM load_profiles WHERE id = ? AND workspace_id = ?;
