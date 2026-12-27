-- 000012_ai_registrations: how ChatGPT knows this app. It is no credential, and stays
-- when the user logs out, so that the next login does not register the app once more.
CREATE TABLE ai_registrations (
  user_id     BIGINT UNSIGNED NOT NULL,
  provider    VARCHAR(20) NOT NULL,                  -- domain.AIProvider
  host_id     VARCHAR(100) NOT NULL,                 -- this installation; random
  client_id   VARCHAR(255) NOT NULL DEFAULT '',      -- '' before the first login
  subject     VARCHAR(255) NOT NULL DEFAULT '',      -- the account that client_id belongs to
  account     VARCHAR(255) NOT NULL DEFAULT '',      -- what the user sees of it
  created_at  DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at  DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (user_id, provider),
  CONSTRAINT fk_ai_registration_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
