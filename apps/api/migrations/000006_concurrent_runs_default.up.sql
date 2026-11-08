-- 000006_concurrent_runs_default: a workspace may run 5 load tests at once by default (was 1).
-- Workspaces still at the old default move with it; any other value was set on purpose.
ALTER TABLE workspace_quotas
  ALTER COLUMN max_concurrent_runs SET DEFAULT 5;

UPDATE workspace_quotas SET max_concurrent_runs = 5 WHERE max_concurrent_runs = 1;
