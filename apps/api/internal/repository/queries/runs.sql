-- Runs: the API creates and reads them (scoped by workspace); the worker
-- claims and finishes them by public id (trusted, unscoped).

-- name: CreateRun :exec
INSERT INTO runs (public_id, kind, workspace_id, created_by, request_id, flow_id, environment_id, load_profile_id,
                  dataset_id, dataset_strategy, request_snapshot, load_snapshot, target_host)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetRun :one
SELECT * FROM runs WHERE public_id = ? AND workspace_id = ?;

-- name: GetRunByPublicID :one
SELECT * FROM runs WHERE public_id = ?;

-- name: ListRuns :many
SELECT * FROM runs
WHERE workspace_id = sqlc.arg('workspace_id')
  AND kind = sqlc.arg('kind')
  AND (sqlc.narg('status') IS NULL OR status = sqlc.narg('status'))
  AND (sqlc.narg('request_id') IS NULL OR request_id = sqlc.narg('request_id'))
  AND (sqlc.narg('flow_id') IS NULL OR flow_id = sqlc.narg('flow_id'))
  AND id < sqlc.arg('before_id')
ORDER BY id DESC
LIMIT ?;

-- name: ListRunsPage :many
SELECT * FROM runs
WHERE workspace_id = sqlc.arg('workspace_id')
  AND kind = sqlc.arg('kind')
  AND (sqlc.narg('status') IS NULL OR status = sqlc.narg('status'))
  AND (sqlc.narg('request_id') IS NULL OR request_id = sqlc.narg('request_id'))
  AND (sqlc.narg('flow_id') IS NULL OR flow_id = sqlc.narg('flow_id'))
ORDER BY id DESC
LIMIT ? OFFSET ?;

-- name: CountRuns :one
SELECT COUNT(*) FROM runs
WHERE workspace_id = sqlc.arg('workspace_id')
  AND kind = sqlc.arg('kind')
  AND (sqlc.narg('status') IS NULL OR status = sqlc.narg('status'))
  AND (sqlc.narg('request_id') IS NULL OR request_id = sqlc.narg('request_id'))
  AND (sqlc.narg('flow_id') IS NULL OR flow_id = sqlc.narg('flow_id'));

-- name: DeleteFinishedRun :execrows
-- Summaries, metrics and logs go with it (ON DELETE CASCADE). Active runs are never deleted.
DELETE FROM runs WHERE public_id = ? AND workspace_id = ? AND status NOT IN ('queued', 'running');

-- name: CountActiveRuns :one
-- Load tests and flows share the concurrency limit; debug sends are exempt.
SELECT COUNT(*) FROM runs WHERE workspace_id = ? AND kind IN ('load', 'flow') AND status IN ('queued', 'running');

-- name: CountRunsSince :one
SELECT COUNT(*) FROM runs WHERE workspace_id = ? AND kind = ? AND queued_at >= ?;

-- name: ClaimRun :execrows
UPDATE runs SET status = 'running', runner_ref = ?, started_at = CURRENT_TIMESTAMP(3), heartbeat_at = CURRENT_TIMESTAMP(3)
WHERE public_id = ? AND status = 'queued';

-- name: HeartbeatRun :exec
UPDATE runs SET heartbeat_at = CURRENT_TIMESTAMP(3) WHERE public_id = ? AND status = 'running';

-- name: FinishRun :execrows
UPDATE runs SET status = ?, k6_exit_code = ?, error_message = ?, log_lines_dropped = ?, finished_at = CURRENT_TIMESTAMP(3)
WHERE public_id = ? AND status = 'running';

-- name: AbortQueuedRun :execrows
UPDATE runs SET status = 'aborted', abort_requested_at = CURRENT_TIMESTAMP(3), finished_at = CURRENT_TIMESTAMP(3)
WHERE public_id = ? AND workspace_id = ? AND status = 'queued';

-- name: RequestRunAbort :execrows
UPDATE runs SET abort_requested_at = COALESCE(abort_requested_at, CURRENT_TIMESTAMP(3))
WHERE public_id = ? AND workspace_id = ? AND status = 'running';

-- name: FailStaleRuns :execrows
-- Runs whose worker stopped heartbeating are failed, never resumed.
UPDATE runs SET status = 'error', error_message = 'worker stopped responding', finished_at = CURRENT_TIMESTAMP(3)
WHERE status = 'running' AND heartbeat_at < ?;

-- name: ListQueuedBefore :many
SELECT public_id, kind FROM runs WHERE status = 'queued' AND queued_at < ? ORDER BY id LIMIT 100;

-- name: InsertRunMetric :exec
INSERT INTO run_metrics (run_id, t_offset_s, vus, requests, failed, rps, avg_ms, p95_ms, error_rate,
                         checks_passed, checks_failed, data_sent, data_recv, status_codes, extra)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE vus = VALUES(vus);

-- name: ListRunMetrics :many
SELECT * FROM run_metrics WHERE run_id = ? ORDER BY t_offset_s;

-- name: UpsertRunSummary :exec
REPLACE INTO run_summaries (run_id, total_requests, failed_requests, error_rate, avg_rps, max_vus,
  dur_avg_ms, dur_p50_ms, dur_p90_ms, dur_p95_ms, dur_p99_ms, dur_max_ms, data_sent_bytes, data_recv_bytes, script_errors,
  thresholds_result, checks, status_codes, raw_summary)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetRunSummary :one
SELECT * FROM run_summaries WHERE run_id = ?;

-- name: ListRunSummaries :many
-- Summaries for a page of runs already filtered by workspace (ListRuns).
SELECT * FROM run_summaries WHERE run_id IN (sqlc.slice('run_ids'));

-- name: InsertRunLog :exec
INSERT INTO run_logs (run_id, seq, t_offset_ms, level, source, vu, iteration, message) VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListRunLogs :many
SELECT * FROM run_logs WHERE run_id = ? AND seq > ? ORDER BY seq LIMIT ?;
