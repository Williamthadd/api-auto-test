ALTER TABLE runs
  DROP KEY idx_runs_ws_status,
  DROP COLUMN abort_requested_at,
  DROP COLUMN heartbeat_at;

ALTER TABLE run_metrics
  DROP COLUMN extra,
  DROP COLUMN status_codes,
  DROP COLUMN data_recv,
  DROP COLUMN data_sent,
  DROP COLUMN checks_failed,
  DROP COLUMN checks_passed,
  DROP COLUMN failed,
  DROP COLUMN requests;
