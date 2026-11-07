-- 000001_init: base schema, translated from docs/reference/schema.sql.
-- MySQL 8.0+, InnoDB, utf8mb4. Later migrations extend it (see docs/decisions.md).

-- ---------------------------------------------------------------
-- 1. Identity & workspace
-- ---------------------------------------------------------------
CREATE TABLE users (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  external_sub  VARCHAR(128) NOT NULL,           -- OIDC "sub" (e.g. Keycloak)
  email         VARCHAR(255) NOT NULL,
  name          VARCHAR(255) NOT NULL DEFAULT '',
  created_at    DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uq_users_sub (external_sub),
  UNIQUE KEY uq_users_email (email)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE workspaces (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  name        VARCHAR(255) NOT NULL,
  created_by  BIGINT UNSIGNED NOT NULL,
  created_at  DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  CONSTRAINT fk_ws_creator FOREIGN KEY (created_by) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE workspace_members (
  workspace_id BIGINT UNSIGNED NOT NULL,
  user_id      BIGINT UNSIGNED NOT NULL,
  role         ENUM('owner','editor','viewer') NOT NULL DEFAULT 'editor',
  created_at   DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (workspace_id, user_id),
  KEY idx_wm_user (user_id),
  CONSTRAINT fk_wm_ws   FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
  CONSTRAINT fk_wm_user FOREIGN KEY (user_id)      REFERENCES users(id)      ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Per-workspace safety limits (anti-abuse)
CREATE TABLE workspace_quotas (
  workspace_id        BIGINT UNSIGNED NOT NULL,
  max_vus             INT UNSIGNED NOT NULL DEFAULT 100,
  max_duration_sec    INT UNSIGNED NOT NULL DEFAULT 600,
  max_concurrent_runs TINYINT UNSIGNED NOT NULL DEFAULT 1,
  max_runs_per_day    INT UNSIGNED NOT NULL DEFAULT 50,
  PRIMARY KEY (workspace_id),
  CONSTRAINT fk_quota_ws FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Target hosts a workspace may test (ownership must be verified)
CREATE TABLE target_allowlist (
  id                 BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  workspace_id       BIGINT UNSIGNED NOT NULL,
  host               VARCHAR(255) NOT NULL,       -- e.g. staging.example.com
  verify_method      ENUM('dns_txt','http_file','manual_admin') NOT NULL DEFAULT 'dns_txt',
  verify_token       CHAR(32) NOT NULL,
  verified_at        DATETIME(3) NULL,
  created_at         DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uq_allow_host (workspace_id, host),
  CONSTRAINT fk_allow_ws FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- ---------------------------------------------------------------
-- 2. Secrets (AES-GCM encrypted in the application; the DB stores ciphertext only)
-- ---------------------------------------------------------------
CREATE TABLE secrets (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  workspace_id BIGINT UNSIGNED NOT NULL,
  ciphertext   VARBINARY(4096) NOT NULL,
  nonce        VARBINARY(12) NOT NULL,
  key_version  SMALLINT UNSIGNED NOT NULL DEFAULT 1,   -- for key rotation
  created_at   DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_secrets_ws (workspace_id),
  CONSTRAINT fk_secrets_ws FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- ---------------------------------------------------------------
-- 3. Auth profiles (reused by collections/requests)
-- ---------------------------------------------------------------
CREATE TABLE auth_profiles (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  workspace_id BIGINT UNSIGNED NOT NULL,
  name         VARCHAR(255) NOT NULL,
  type         ENUM('none','bearer','basic','api_key','oauth2_client_credentials','login_flow') NOT NULL,
  -- NON-secret config: tokenUrl, clientId, scope, header name, username, login endpoint, ...
  config       JSON NOT NULL,
  -- one primary secret: token / password / client_secret / api key value
  secret_id    BIGINT UNSIGNED NULL,
  created_at   DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at   DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uq_auth_name (workspace_id, name),
  CONSTRAINT fk_auth_ws     FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
  CONSTRAINT fk_auth_secret FOREIGN KEY (secret_id)    REFERENCES secrets(id)    ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- ---------------------------------------------------------------
-- 4. Environments & variables ({{var}})
-- ---------------------------------------------------------------
CREATE TABLE environments (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  workspace_id BIGINT UNSIGNED NOT NULL,
  name         VARCHAR(255) NOT NULL,                -- Staging, UAT, ...
  created_at   DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uq_env_name (workspace_id, name),
  CONSTRAINT fk_env_ws FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE environment_variables (
  id             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  environment_id BIGINT UNSIGNED NOT NULL,
  var_key        VARCHAR(128) NOT NULL,
  var_value      TEXT NULL,                          -- NULL when is_secret = 1
  is_secret      TINYINT(1) NOT NULL DEFAULT 0,
  secret_id      BIGINT UNSIGNED NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_envvar (environment_id, var_key),
  CONSTRAINT fk_envvar_env    FOREIGN KEY (environment_id) REFERENCES environments(id) ON DELETE CASCADE,
  CONSTRAINT fk_envvar_secret FOREIGN KEY (secret_id)      REFERENCES secrets(id)      ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- ---------------------------------------------------------------
-- 5. Collections (nested folders) & requests
-- ---------------------------------------------------------------
CREATE TABLE collections (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  workspace_id    BIGINT UNSIGNED NOT NULL,
  parent_id       BIGINT UNSIGNED NULL,              -- NULL = root collection
  name            VARCHAR(255) NOT NULL,
  auth_profile_id BIGINT UNSIGNED NULL,              -- inherited by children/requests
  sort_order      INT NOT NULL DEFAULT 0,
  created_at      DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at      DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_col_ws_parent (workspace_id, parent_id, sort_order),
  CONSTRAINT fk_col_ws     FOREIGN KEY (workspace_id)    REFERENCES workspaces(id)    ON DELETE CASCADE,
  CONSTRAINT fk_col_parent FOREIGN KEY (parent_id)       REFERENCES collections(id)   ON DELETE CASCADE,
  CONSTRAINT fk_col_auth   FOREIGN KEY (auth_profile_id) REFERENCES auth_profiles(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE requests (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  collection_id   BIGINT UNSIGNED NOT NULL,
  name            VARCHAR(255) NOT NULL,
  method          ENUM('GET','POST','PUT','PATCH','DELETE','HEAD','OPTIONS') NOT NULL DEFAULT 'GET',
  url             VARCHAR(2048) NOT NULL,            -- may contain {{var}}
  query_params    JSON NOT NULL,                     -- [{"key":"","value":"","enabled":true}]
  headers         JSON NOT NULL,                     -- same shape
  body_type       ENUM('none','json','raw','form_urlencoded','multipart') NOT NULL DEFAULT 'none',
  body            MEDIUMTEXT NULL,
  auth_mode       ENUM('inherit','none','profile') NOT NULL DEFAULT 'inherit',
  auth_profile_id BIGINT UNSIGNED NULL,              -- used when auth_mode = 'profile'
  sort_order      INT NOT NULL DEFAULT 0,
  created_at      DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at      DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_req_col (collection_id, sort_order),
  CONSTRAINT fk_req_col  FOREIGN KEY (collection_id)   REFERENCES collections(id)   ON DELETE CASCADE,
  CONSTRAINT fk_req_auth FOREIGN KEY (auth_profile_id) REFERENCES auth_profiles(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- ---------------------------------------------------------------
-- 6. Load profiles (reusable load presets)
-- ---------------------------------------------------------------
CREATE TABLE load_profiles (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  workspace_id BIGINT UNSIGNED NOT NULL,
  name         VARCHAR(255) NOT NULL,                -- "Spike 2000 VU", "Soak 1 hour"
  kind         ENUM('load','stress','spike','soak','custom') NOT NULL DEFAULT 'load',
  -- stages/executor in k6 "options" format: {"stages":[...]} or {"scenarios":{...}}
  k6_options   JSON NOT NULL,
  -- [{"metric":"http_req_duration","expr":"p(95)<500"}, {"metric":"http_req_failed","expr":"rate<0.01"}]
  thresholds   JSON NOT NULL,
  think_time_ms INT UNSIGNED NOT NULL DEFAULT 0,
  created_at   DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at   DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uq_lp_name (workspace_id, name),
  CONSTRAINT fk_lp_ws FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- ---------------------------------------------------------------
-- 7. Runs (execution history)
-- ---------------------------------------------------------------
CREATE TABLE runs (
  id                 BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id          CHAR(26) NOT NULL,              -- ULID, used in URLs/WebSocket
  workspace_id       BIGINT UNSIGNED NOT NULL,
  created_by         BIGINT UNSIGNED NOT NULL,
  request_id         BIGINT UNSIGNED NULL,           -- NULL once the request is deleted
  environment_id     BIGINT UNSIGNED NULL,
  load_profile_id    BIGINT UNSIGNED NULL,
  -- SNAPSHOTS keep history reproducible even after the request is edited.
  -- They hold the templated definition and NON-secret values only.
  request_snapshot   JSON NOT NULL,
  load_snapshot      JSON NOT NULL,
  target_host        VARCHAR(255) NOT NULL,          -- resolved target, for audit/allowlist
  status             ENUM('queued','running','passed','failed','aborted','error') NOT NULL DEFAULT 'queued',
  k6_exit_code       SMALLINT NULL,                  -- 99 = thresholds crossed
  error_message      VARCHAR(1024) NULL,
  runner_ref         VARCHAR(255) NULL,              -- K8s Job name / container id
  queued_at          DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  started_at         DATETIME(3) NULL,
  finished_at        DATETIME(3) NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_runs_public (public_id),
  KEY idx_runs_ws_time (workspace_id, queued_at),
  KEY idx_runs_status (status, queued_at),
  CONSTRAINT fk_runs_ws   FOREIGN KEY (workspace_id)    REFERENCES workspaces(id),
  CONSTRAINT fk_runs_user FOREIGN KEY (created_by)      REFERENCES users(id),
  CONSTRAINT fk_runs_req  FOREIGN KEY (request_id)      REFERENCES requests(id)      ON DELETE SET NULL,
  CONSTRAINT fk_runs_env  FOREIGN KEY (environment_id)  REFERENCES environments(id)  ON DELETE SET NULL,
  CONSTRAINT fk_runs_lp   FOREIGN KEY (load_profile_id) REFERENCES load_profiles(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Final summary (one row per run)
CREATE TABLE run_summaries (
  run_id            BIGINT UNSIGNED NOT NULL,
  total_requests    BIGINT UNSIGNED NOT NULL DEFAULT 0,
  failed_requests   BIGINT UNSIGNED NOT NULL DEFAULT 0,
  error_rate        DECIMAL(6,5) NOT NULL DEFAULT 0,
  avg_rps           DECIMAL(12,2) NOT NULL DEFAULT 0,
  max_vus           INT UNSIGNED NOT NULL DEFAULT 0,
  dur_avg_ms        DECIMAL(12,3) NOT NULL DEFAULT 0,
  dur_p50_ms        DECIMAL(12,3) NOT NULL DEFAULT 0,
  dur_p90_ms        DECIMAL(12,3) NOT NULL DEFAULT 0,
  dur_p95_ms        DECIMAL(12,3) NOT NULL DEFAULT 0,
  dur_p99_ms        DECIMAL(12,3) NOT NULL DEFAULT 0,
  dur_max_ms        DECIMAL(12,3) NOT NULL DEFAULT 0,
  data_sent_bytes   BIGINT UNSIGNED NOT NULL DEFAULT 0,
  data_recv_bytes   BIGINT UNSIGNED NOT NULL DEFAULT 0,
  thresholds_result JSON NULL,                       -- {"http_req_duration p(95)<500": true, ...}
  checks            JSON NULL,                       -- [{"name":"status 2xx","passes":..,"fails":..}]
  status_codes      JSON NULL,                       -- {"200": 12000, "500": 31}
  raw_summary       JSON NULL,                       -- --summary-export output as-is
  PRIMARY KEY (run_id),
  CONSTRAINT fk_sum_run FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Aggregated time series (e.g. one row per second) for history charts.
-- Raw per-request metrics are NOT stored in MySQL.
CREATE TABLE run_metrics (
  run_id      BIGINT UNSIGNED NOT NULL,
  t_offset_s  INT UNSIGNED NOT NULL,                 -- seconds since started_at
  vus         INT UNSIGNED NOT NULL DEFAULT 0,
  rps         DECIMAL(12,2) NOT NULL DEFAULT 0,
  avg_ms      DECIMAL(12,3) NOT NULL DEFAULT 0,
  p95_ms      DECIMAL(12,3) NOT NULL DEFAULT 0,
  error_rate  DECIMAL(6,5) NOT NULL DEFAULT 0,
  PRIMARY KEY (run_id, t_offset_s),
  CONSTRAINT fk_metrics_run FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- ---------------------------------------------------------------
-- 8. Audit log (who ran what against where)
-- ---------------------------------------------------------------
CREATE TABLE audit_logs (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  workspace_id BIGINT UNSIGNED NULL,
  user_id      BIGINT UNSIGNED NULL,
  action       VARCHAR(64) NOT NULL,                 -- run.start, run.abort, secret.update, ...
  entity_type  VARCHAR(32) NULL,
  entity_id    VARCHAR(64) NULL,
  meta         JSON NULL,
  ip           VARCHAR(45) NULL,
  created_at   DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_audit_ws_time (workspace_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
