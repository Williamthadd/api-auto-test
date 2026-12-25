-- name: ListFlows :many
SELECT * FROM flows WHERE workspace_id = ? ORDER BY name, id;

-- name: GetFlow :one
SELECT * FROM flows WHERE id = ? AND workspace_id = ?;

-- name: CreateFlow :execresult
INSERT INTO flows (workspace_id, name, definition) VALUES (?, ?, ?);

-- name: UpdateFlow :execrows
UPDATE flows SET name = ?, definition = ? WHERE id = ? AND workspace_id = ?;

-- name: DeleteFlow :execrows
DELETE FROM flows WHERE id = ? AND workspace_id = ?;

-- name: ListLatestFlowRuns :many
-- The newest run of every flow in the workspace.
SELECT r.flow_id, r.public_id, r.status, r.queued_at, r.started_at, r.finished_at FROM runs r
WHERE r.id IN (
  SELECT MAX(n.id) FROM runs n WHERE n.workspace_id = ? AND n.kind = 'flow' AND n.flow_id IS NOT NULL GROUP BY n.flow_id
);

-- name: ListRequestIDsIn :many
-- Which of the given requests belong to the workspace.
SELECT r.id FROM requests r JOIN collections c ON c.id = r.collection_id
WHERE c.workspace_id = sqlc.arg('workspace_id') AND r.id IN (sqlc.slice('ids'));

-- name: CreateRunFlow :exec
INSERT INTO run_flows (run_id, snapshot) SELECT r.id, sqlc.arg('snapshot') FROM runs r WHERE r.public_id = sqlc.arg('public_id');

-- name: GetRunFlow :one
SELECT snapshot FROM run_flows WHERE run_id = ?;

-- name: CreateRunStep :exec
INSERT INTO run_steps (run_id, seq, node_id, name, method)
SELECT r.id, sqlc.arg('seq'), sqlc.arg('node_id'), sqlc.arg('name'), sqlc.arg('method') FROM runs r WHERE r.public_id = sqlc.arg('public_id');

-- name: UpdateRunStep :exec
UPDATE run_steps SET status = ?, http_status = ?, attempts = ?, duration_ms = ?, error_message = ?, detail = ?
WHERE run_id = ? AND seq = ?;

-- name: ListRunSteps :many
-- Without detail: bodies are loaded one step at a time.
SELECT run_id, seq, node_id, name, method, status, http_status, attempts, duration_ms, error_message
FROM run_steps WHERE run_id = ? ORDER BY seq;

-- name: GetRunStep :one
SELECT * FROM run_steps WHERE run_id = ? AND node_id = ?;

-- name: CountRunSteps :many
SELECT run_id, status, COUNT(*) AS steps FROM run_steps WHERE run_id IN (sqlc.slice('run_ids')) GROUP BY run_id, status;
