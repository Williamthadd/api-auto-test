ALTER TABLE workspace_quotas DROP COLUMN max_flow_runs_per_day;

DROP TABLE run_steps;
DROP TABLE run_flows;

-- The old kind column cannot represent flow runs.
DELETE FROM runs WHERE kind = 'flow';

ALTER TABLE runs
  DROP FOREIGN KEY fk_runs_flow,
  DROP COLUMN flow_id,
  MODIFY COLUMN kind ENUM('load','debug') NOT NULL DEFAULT 'load';

DROP TABLE flows;
