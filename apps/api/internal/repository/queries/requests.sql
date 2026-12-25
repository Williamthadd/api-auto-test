-- Requests are scoped through their collection's workspace.

-- name: ListRequestSummaries :many
SELECT r.id, r.collection_id, r.name, r.protocol, r.method, r.sort_order, r.updated_at
FROM requests r
JOIN collections c ON c.id = r.collection_id
WHERE c.workspace_id = ?
ORDER BY r.collection_id, r.sort_order, r.id;

-- name: ListRequestsInWorkspace :many
SELECT r.* FROM requests r
JOIN collections c ON c.id = r.collection_id
WHERE c.workspace_id = ?
ORDER BY r.collection_id, r.sort_order, r.id;

-- name: GetRequest :one
SELECT r.* FROM requests r
JOIN collections c ON c.id = r.collection_id
WHERE r.id = ? AND c.workspace_id = ?;

-- name: CreateRequest :execresult
INSERT INTO requests (
  collection_id, name, protocol, method, url, query_params, headers, cookies, body_type, body,
  graphql_query, graphql_variables, graphql_operation_name, ws_config, checks, settings,
  insecure_skip_tls, auth_mode, auth_profile_id, hooks_script, file_script, sort_order
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateRequest :execrows
UPDATE requests SET
  requests.name = ?, requests.protocol = ?, requests.method = ?, requests.url = ?,
  requests.query_params = ?, requests.headers = ?, requests.cookies = ?,
  requests.body_type = ?, requests.body = ?,
  requests.graphql_query = ?, requests.graphql_variables = ?, requests.graphql_operation_name = ?,
  requests.ws_config = ?, requests.checks = ?, requests.settings = ?, requests.insecure_skip_tls = ?,
  requests.auth_mode = ?, requests.auth_profile_id = ?, requests.hooks_script = ?, requests.file_script = ?
WHERE requests.id = sqlc.arg('id')
  AND requests.collection_id IN (SELECT c.id FROM collections c WHERE c.workspace_id = sqlc.arg('workspace_id'));

-- name: SetRequestPosition :execrows
UPDATE requests SET requests.collection_id = ?, requests.sort_order = ?
WHERE requests.id = sqlc.arg('id')
  AND requests.collection_id IN (SELECT c.id FROM collections c WHERE c.workspace_id = sqlc.arg('workspace_id'));

-- name: DeleteRequest :execrows
DELETE FROM requests
WHERE requests.id = sqlc.arg('id')
  AND requests.collection_id IN (SELECT c.id FROM collections c WHERE c.workspace_id = sqlc.arg('workspace_id'));

-- name: NextRequestSortOrder :one
SELECT CAST(COALESCE(MAX(sort_order), -1) + 1 AS SIGNED) AS next_sort FROM requests WHERE collection_id = ?;
