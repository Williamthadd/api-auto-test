-- name: ListAIConnections :many
-- Without the credential.
SELECT provider, method, account, updated_at FROM ai_connections WHERE user_id = ? ORDER BY provider;

-- name: GetAIConnection :one
SELECT * FROM ai_connections WHERE user_id = ? AND provider = ?;

-- name: SaveAIConnection :exec
INSERT INTO ai_connections (user_id, provider, method, account, ciphertext, nonce, key_version)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE method = VALUES(method), account = VALUES(account), ciphertext = VALUES(ciphertext),
  nonce = VALUES(nonce), key_version = VALUES(key_version);

-- name: UpdateAICredential :execrows
UPDATE ai_connections SET ciphertext = ?, nonce = ?, key_version = ?, updated_at = updated_at WHERE id = ?;

-- name: DeleteAIConnection :execrows
DELETE FROM ai_connections WHERE user_id = ? AND provider = ?;

-- name: CreateAIRegistration :exec
-- Keeps one that exists.
INSERT INTO ai_registrations (user_id, provider, host_id) VALUES (?, ?, ?)
ON DUPLICATE KEY UPDATE updated_at = updated_at;

-- name: GetAIRegistration :one
SELECT host_id, client_id, subject, account FROM ai_registrations WHERE user_id = ? AND provider = ?;

-- name: SaveAIRegistration :exec
UPDATE ai_registrations SET client_id = ?, subject = ?, account = ? WHERE user_id = ? AND provider = ?;

-- name: ListAIConnectionsNeedingRotation :many
SELECT id, user_id, ciphertext, nonce, key_version FROM ai_connections
WHERE key_version <> sqlc.arg('current_version') AND id > sqlc.arg('after_id')
ORDER BY id
LIMIT ?;

-- name: CountAIConnectionsByKeyVersion :many
SELECT key_version, COUNT(*) AS n FROM ai_connections GROUP BY key_version ORDER BY key_version;

-- name: CreateAIChat :execlastid
INSERT INTO ai_chats (workspace_id, user_id, title, provider, model, setup) VALUES (?, ?, ?, ?, ?, ?);

-- name: ListAIChats :many
SELECT id, title, provider, model, busy_until, created_at, updated_at FROM ai_chats
WHERE workspace_id = ? AND user_id = ?
ORDER BY updated_at DESC, id DESC
LIMIT 100;

-- name: GetAIChat :one
SELECT * FROM ai_chats WHERE id = ? AND workspace_id = ? AND user_id = ?;

-- name: DeleteAIChat :execrows
DELETE FROM ai_chats
WHERE id = ? AND workspace_id = ? AND user_id = ? AND (busy_until IS NULL OR busy_until < sqlc.arg('now'));

-- name: LockAIChat :execrows
UPDATE ai_chats SET busy_until = sqlc.arg('until')
WHERE id = ? AND workspace_id = ? AND user_id = ? AND (busy_until IS NULL OR busy_until < sqlc.arg('now'));

-- name: ExtendAIChat :execrows
UPDATE ai_chats SET busy_until = sqlc.arg('until') WHERE id = ? AND workspace_id = ? AND user_id = ?;

-- name: UnlockAIChat :exec
UPDATE ai_chats SET busy_until = NULL WHERE id = ? AND workspace_id = ? AND user_id = ?;

-- name: SetAIChatConfirm :exec
UPDATE ai_chats SET confirm = ? WHERE id = ? AND workspace_id = ? AND user_id = ?;

-- name: ListAIChatEntries :many
SELECT e.* FROM ai_chat_entries e JOIN ai_chats c ON c.id = e.chat_id
WHERE e.chat_id = ? AND c.workspace_id = ? AND c.user_id = ?
ORDER BY e.seq;

-- name: InsertAIChatEntry :exec
-- Only after ExtendAIChat in the same transaction, which checks whose chat it is.
INSERT INTO ai_chat_entries (chat_id, seq, kind, content, native) VALUES (?, ?, ?, ?, ?);
