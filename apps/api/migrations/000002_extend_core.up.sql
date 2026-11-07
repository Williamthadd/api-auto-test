-- 000002_extend_core: users/workspaces bookkeeping, expanded auth profiles,
-- multi-protocol requests, script hooks, structured load profiles.

-- Admins may verify allowlist hosts manually and change workspace quotas.
ALTER TABLE users ADD COLUMN is_admin TINYINT(1) NOT NULL DEFAULT 0 AFTER name;

ALTER TABLE workspaces
  ADD COLUMN updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) AFTER created_at;

ALTER TABLE secrets
  ADD COLUMN updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) AFTER created_at;

ALTER TABLE environments
  ADD COLUMN updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) AFTER created_at;

-- ---------------------------------------------------------------
-- Auth profiles: all supported types; any number of named secrets per profile.
-- ---------------------------------------------------------------
ALTER TABLE auth_profiles
  MODIFY COLUMN type ENUM('none','bearer','basic','digest','api_key','oauth2_client_credentials',
                          'oauth2_password','login_flow','cookie_session') NOT NULL;

CREATE TABLE auth_profile_secrets (
  auth_profile_id BIGINT UNSIGNED NOT NULL,
  secret_key      VARCHAR(64) NOT NULL,             -- token, password, clientSecret, value, ...
  secret_id       BIGINT UNSIGNED NOT NULL,
  PRIMARY KEY (auth_profile_id, secret_key),
  UNIQUE KEY uq_aps_secret (secret_id),
  CONSTRAINT fk_aps_profile FOREIGN KEY (auth_profile_id) REFERENCES auth_profiles(id) ON DELETE CASCADE,
  CONSTRAINT fk_aps_secret  FOREIGN KEY (secret_id)       REFERENCES secrets(id)       ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

INSERT INTO auth_profile_secrets (auth_profile_id, secret_key, secret_id)
  SELECT id, 'primary', secret_id FROM auth_profiles WHERE secret_id IS NOT NULL;

ALTER TABLE auth_profiles DROP FOREIGN KEY fk_auth_secret;
ALTER TABLE auth_profiles DROP COLUMN secret_id;

-- ---------------------------------------------------------------
-- Collections: hooks module inherited by children (nearest ancestor wins).
-- ---------------------------------------------------------------
ALTER TABLE collections ADD COLUMN hooks_script MEDIUMTEXT NULL AFTER auth_profile_id;

-- ---------------------------------------------------------------
-- Requests: REST / GraphQL / WebSocket.
-- ---------------------------------------------------------------
ALTER TABLE requests
  ADD COLUMN protocol ENUM('rest','graphql','websocket') NOT NULL DEFAULT 'rest' AFTER name,
  MODIFY COLUMN body_type ENUM('none','json','raw','form_urlencoded','multipart','binary') NOT NULL DEFAULT 'none',
  ADD COLUMN cookies JSON NULL AFTER headers,                       -- [{"key","value","enabled"}]
  ADD COLUMN graphql_query MEDIUMTEXT NULL AFTER body,
  ADD COLUMN graphql_variables MEDIUMTEXT NULL AFTER graphql_query,  -- JSON text, may contain {{templates}}
  ADD COLUMN graphql_operation_name VARCHAR(255) NULL AFTER graphql_variables,
  ADD COLUMN ws_config JSON NULL AFTER graphql_operation_name,       -- subprotocols, steps, session mode
  ADD COLUMN checks JSON NULL AFTER ws_config,                       -- [{"type":"status_in",...}]
  ADD COLUMN settings JSON NULL AFTER checks,                        -- timeoutMs, redirects, graphql GET
  ADD COLUMN insecure_skip_tls TINYINT(1) NOT NULL DEFAULT 0 AFTER settings,
  ADD COLUMN hooks_script MEDIUMTEXT NULL AFTER auth_profile_id;     -- NULL = inherit from collection

-- ---------------------------------------------------------------
-- Load profiles: `spec` holds the validated load model (executor, stages,
-- think time), NOT raw k6 options; the worker translates it into k6
-- scenarios. Think time moves into the spec (fixed or random range).
-- ---------------------------------------------------------------
ALTER TABLE load_profiles RENAME COLUMN k6_options TO spec;
ALTER TABLE load_profiles DROP COLUMN think_time_ms;
