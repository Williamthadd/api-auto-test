-- 000008_flows: automation flows (requests run in order, passing data along) and their runs.

CREATE TABLE flows (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  workspace_id  BIGINT UNSIGNED NOT NULL,
  name          VARCHAR(255) NOT NULL,
  definition    JSON NOT NULL,                       -- {"nodes": [...], "edges": [...]} (domain.FlowSpec)
  created_at    DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at    DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uq_flow_name (workspace_id, name),
  CONSTRAINT fk_flow_ws FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

ALTER TABLE runs
  MODIFY COLUMN kind ENUM('load','debug','flow') NOT NULL DEFAULT 'load',
  ADD COLUMN flow_id BIGINT UNSIGNED NULL AFTER request_id,          -- NULL once the flow is deleted
  ADD CONSTRAINT fk_runs_flow FOREIGN KEY (flow_id) REFERENCES flows(id) ON DELETE SET NULL;

-- What a flow run executes: its steps in order, with every request as it was
-- when the run started (no secret values). Kept out of runs because it holds
-- whole requests, and lists and heartbeats read entire runs rows.
CREATE TABLE run_flows (
  run_id        BIGINT UNSIGNED NOT NULL,
  snapshot      JSON NOT NULL,
  PRIMARY KEY (run_id),
  CONSTRAINT fk_run_flow_run FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- One row per step, inserted as 'pending' when the run is created. detail holds
-- the masked, size-limited request and response, the check results and the
-- values passed in.
CREATE TABLE run_steps (
  run_id        BIGINT UNSIGNED NOT NULL,
  seq           INT UNSIGNED NOT NULL,               -- position in the run, from 0
  node_id       VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL, -- box on the canvas
  name          VARCHAR(255) NOT NULL,
  method        VARCHAR(16) NOT NULL,
  status        ENUM('pending','running','passed','failed','skipped') NOT NULL DEFAULT 'pending',
  http_status   SMALLINT UNSIGNED NULL,
  attempts      INT UNSIGNED NOT NULL DEFAULT 0,
  duration_ms   INT UNSIGNED NOT NULL DEFAULT 0,
  error_message VARCHAR(1024) NULL,
  detail        JSON NULL,
  PRIMARY KEY (run_id, seq),
  UNIQUE KEY uq_step_node (run_id, node_id),
  CONSTRAINT fk_step_run FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Flow runs are light (one user) and frequent while a flow is being built, so
-- they have a daily limit of their own instead of using up the load tests'.
ALTER TABLE workspace_quotas
  ADD COLUMN max_flow_runs_per_day INT UNSIGNED NOT NULL DEFAULT 500;
