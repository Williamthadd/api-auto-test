-- 000004_run_execution: per-second metric detail, run heartbeats and abort requests.

ALTER TABLE run_metrics
  ADD COLUMN requests      INT UNSIGNED    NOT NULL DEFAULT 0 AFTER vus,
  ADD COLUMN failed        INT UNSIGNED    NOT NULL DEFAULT 0 AFTER requests,
  ADD COLUMN checks_passed INT UNSIGNED    NOT NULL DEFAULT 0 AFTER error_rate,
  ADD COLUMN checks_failed INT UNSIGNED    NOT NULL DEFAULT 0 AFTER checks_passed,
  ADD COLUMN data_sent     BIGINT UNSIGNED NOT NULL DEFAULT 0 AFTER checks_failed,
  ADD COLUMN data_recv     BIGINT UNSIGNED NOT NULL DEFAULT 0 AFTER data_sent,
  ADD COLUMN status_codes  JSON NULL AFTER data_recv,       -- {"200": 98, "500": 2}
  ADD COLUMN extra         JSON NULL AFTER status_codes;    -- protocol-specific (ws, script errors)

ALTER TABLE runs
  ADD COLUMN heartbeat_at       DATETIME(3) NULL AFTER started_at,  -- worker liveness while running
  ADD COLUMN abort_requested_at DATETIME(3) NULL AFTER heartbeat_at,
  ADD KEY idx_runs_ws_status (workspace_id, status);
