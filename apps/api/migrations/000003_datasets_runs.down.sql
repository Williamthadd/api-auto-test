-- Reverse of 000003_datasets_runs (quota backfill rows are kept: harmless).
DROP TABLE IF EXISTS run_logs;

ALTER TABLE runs
  DROP FOREIGN KEY fk_runs_ds;
ALTER TABLE runs
  DROP COLUMN log_lines_dropped,
  DROP COLUMN dataset_strategy,
  DROP COLUMN dataset_id,
  DROP COLUMN kind;

DROP TABLE IF EXISTS dataset_contents;
DROP TABLE IF EXISTS datasets;
