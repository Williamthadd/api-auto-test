-- 000003_datasets_runs: datasets for data-driven tests, run kinds, bounded run logs.

CREATE TABLE datasets (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  workspace_id  BIGINT UNSIGNED NOT NULL,
  name          VARCHAR(255) NOT NULL,
  format        ENUM('csv','json') NOT NULL,
  row_count     INT UNSIGNED NOT NULL,
  column_names  JSON NOT NULL,                       -- ["email","password",...]
  size_bytes    INT UNSIGNED NOT NULL,               -- plaintext size
  sha256        CHAR(64) NOT NULL,                   -- of the plaintext, for dedup/integrity
  created_by    BIGINT UNSIGNED NULL,
  created_at    DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uq_dataset_name (workspace_id, name),
  CONSTRAINT fk_ds_ws   FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
  CONSTRAINT fk_ds_user FOREIGN KEY (created_by)   REFERENCES users(id)      ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- File content, AES-GCM encrypted like secrets: datasets often carry
-- per-VU credentials. Kept apart from metadata so listings stay light.
CREATE TABLE dataset_contents (
  dataset_id  BIGINT UNSIGNED NOT NULL,
  ciphertext  MEDIUMBLOB NOT NULL,
  nonce       VARBINARY(12) NOT NULL,
  key_version SMALLINT UNSIGNED NOT NULL,
  PRIMARY KEY (dataset_id),
  CONSTRAINT fk_dsc_ds FOREIGN KEY (dataset_id) REFERENCES datasets(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

ALTER TABLE runs
  ADD COLUMN kind ENUM('load','debug') NOT NULL DEFAULT 'load' AFTER public_id,
  ADD COLUMN dataset_id BIGINT UNSIGNED NULL AFTER load_profile_id,
  ADD COLUMN dataset_strategy ENUM('sequential','random','per-vu','unique-once') NULL AFTER dataset_id,
  ADD COLUMN log_lines_dropped INT UNSIGNED NOT NULL DEFAULT 0 AFTER error_message,
  ADD CONSTRAINT fk_runs_ds FOREIGN KEY (dataset_id) REFERENCES datasets(id) ON DELETE SET NULL;

-- Script/engine log lines captured from k6, secrets masked before insert.
-- Bounded per run by the worker; overflow is counted in runs.log_lines_dropped.
CREATE TABLE run_logs (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  run_id      BIGINT UNSIGNED NOT NULL,
  seq         INT UNSIGNED NOT NULL,
  t_offset_ms INT UNSIGNED NOT NULL,
  level       ENUM('debug','info','warn','error') NOT NULL DEFAULT 'info',
  source      ENUM('script','engine','k6') NOT NULL DEFAULT 'script',
  vu          INT UNSIGNED NULL,
  iteration   BIGINT UNSIGNED NULL,
  message     VARCHAR(4096) NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_runlog_seq (run_id, seq),
  CONSTRAINT fk_runlog_run FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Every workspace has a quota row; the app creates it with the workspace.
-- Backfill for workspaces created before this migration.
INSERT INTO workspace_quotas (workspace_id)
  SELECT w.id FROM workspaces w LEFT JOIN workspace_quotas q ON q.workspace_id = w.id
  WHERE q.workspace_id IS NULL;
