-- 000011_ai_chats: the AI chat panel. A chat belongs to one user in one workspace.

-- A user's key or login of an AI provider. The credential is encrypted and never
-- leaves the API; account is what the user sees of it.
CREATE TABLE ai_connections (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  user_id      BIGINT UNSIGNED NOT NULL,
  provider     VARCHAR(20) NOT NULL,                 -- domain.AIProvider
  method       ENUM('key','login') NOT NULL,
  account      VARCHAR(255) NOT NULL DEFAULT '',
  ciphertext   BLOB NOT NULL,
  nonce        VARBINARY(12) NOT NULL,
  key_version  SMALLINT UNSIGNED NOT NULL,
  created_at   DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at   DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ai_connections (user_id, provider),
  CONSTRAINT fk_ai_connection_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- provider, model and setup (instructions and tools) never change: a provider may
-- refuse a conversation whose beginning is not what it was.
CREATE TABLE ai_chats (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  workspace_id  BIGINT UNSIGNED NOT NULL,
  user_id       BIGINT UNSIGNED NOT NULL,
  title         VARCHAR(255) NOT NULL,
  provider      VARCHAR(20) NOT NULL,
  model         VARCHAR(200) NOT NULL,
  setup         LONGTEXT NOT NULL,
  confirm       LONGTEXT NULL,                       -- domain.AIConfirm: a delete that waits for the user
  busy_until    DATETIME(3) NULL,                    -- the AI is answering; a time, so a crash frees the chat
  created_at    DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at    DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_ai_chats_owner (workspace_id, user_id, updated_at),
  CONSTRAINT fk_ai_chat_ws   FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
  CONSTRAINT fk_ai_chat_user FOREIGN KEY (user_id)      REFERENCES users(id)      ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- What was said and done, in order; only ever appended to. native is the answer
-- exactly as the provider sent it, which has to be sent back unchanged. It is text,
-- because MySQL reorders the keys of JSON columns.
CREATE TABLE ai_chat_entries (
  chat_id     BIGINT UNSIGNED NOT NULL,
  seq         INT UNSIGNED NOT NULL,
  kind        ENUM('user','assistant','result') NOT NULL,
  content     LONGTEXT NOT NULL,
  native      LONGTEXT NULL,
  created_at  DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (chat_id, seq),
  CONSTRAINT fk_ai_entry_chat FOREIGN KEY (chat_id) REFERENCES ai_chats(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
