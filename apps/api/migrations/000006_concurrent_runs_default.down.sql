UPDATE workspace_quotas SET max_concurrent_runs = 1 WHERE max_concurrent_runs = 5;

ALTER TABLE workspace_quotas
  ALTER COLUMN max_concurrent_runs SET DEFAULT 1;
