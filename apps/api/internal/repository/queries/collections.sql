-- name: ListCollections :many
SELECT * FROM collections WHERE workspace_id = ? ORDER BY sort_order, id;

-- name: GetCollection :one
SELECT * FROM collections WHERE id = ? AND workspace_id = ?;

-- name: CreateCollection :execresult
INSERT INTO collections (workspace_id, parent_id, name, auth_profile_id, hooks_script, sort_order)
VALUES (?, ?, ?, ?, ?, ?);

-- name: UpdateCollection :execrows
UPDATE collections SET name = ?, auth_profile_id = ?, hooks_script = ? WHERE id = ? AND workspace_id = ?;

-- name: SetCollectionPosition :execrows
UPDATE collections SET parent_id = ?, sort_order = ? WHERE id = ? AND workspace_id = ?;

-- name: DeleteCollection :execrows
DELETE FROM collections WHERE id = ? AND workspace_id = ?;

-- name: NextCollectionSortOrder :one
SELECT CAST(COALESCE(MAX(sort_order), -1) + 1 AS SIGNED) AS next_sort
FROM collections WHERE workspace_id = ? AND parent_id <=> sqlc.narg('parent_id');
