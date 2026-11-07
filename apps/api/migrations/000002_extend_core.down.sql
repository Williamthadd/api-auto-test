-- Reverse of 000002_extend_core. Lossy by nature: values that the old
-- schema cannot represent are dropped or coerced (noted per statement).

ALTER TABLE load_profiles ADD COLUMN think_time_ms INT UNSIGNED NOT NULL DEFAULT 0 AFTER thresholds;
ALTER TABLE load_profiles RENAME COLUMN spec TO k6_options;

-- 'binary' bodies have no equivalent; keep the content as raw.
UPDATE requests SET body_type = 'raw' WHERE body_type = 'binary';
ALTER TABLE requests
  DROP COLUMN hooks_script,
  DROP COLUMN insecure_skip_tls,
  DROP COLUMN settings,
  DROP COLUMN checks,
  DROP COLUMN ws_config,
  DROP COLUMN graphql_operation_name,
  DROP COLUMN graphql_variables,
  DROP COLUMN graphql_query,
  DROP COLUMN cookies,
  MODIFY COLUMN body_type ENUM('none','json','raw','form_urlencoded','multipart') NOT NULL DEFAULT 'none',
  DROP COLUMN protocol;

ALTER TABLE collections DROP COLUMN hooks_script;

-- Restore the single secret column (keeps one secret per profile).
ALTER TABLE auth_profiles ADD COLUMN secret_id BIGINT UNSIGNED NULL AFTER config;
UPDATE auth_profiles ap
  JOIN (SELECT auth_profile_id, MIN(secret_id) AS secret_id FROM auth_profile_secrets GROUP BY auth_profile_id) s
    ON s.auth_profile_id = ap.id
  SET ap.secret_id = s.secret_id;
ALTER TABLE auth_profiles
  ADD CONSTRAINT fk_auth_secret FOREIGN KEY (secret_id) REFERENCES secrets(id) ON DELETE SET NULL;
DROP TABLE auth_profile_secrets;

-- Types unknown to the old schema cannot be kept.
DELETE FROM auth_profiles WHERE type IN ('digest','oauth2_password','cookie_session');
ALTER TABLE auth_profiles
  MODIFY COLUMN type ENUM('none','bearer','basic','api_key','oauth2_client_credentials','login_flow') NOT NULL;

ALTER TABLE environments DROP COLUMN updated_at;
ALTER TABLE secrets DROP COLUMN updated_at;
ALTER TABLE workspaces DROP COLUMN updated_at;
ALTER TABLE users DROP COLUMN is_admin;
