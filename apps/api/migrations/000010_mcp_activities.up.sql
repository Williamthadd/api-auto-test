-- 000010_mcp_activities: what AI tools did through the MCP server, shown in the app.

-- One row per tool call, reads and refused calls included. The row is written
-- as 'started' before the tool runs, so a call that is cut off still shows.
-- summary and detail are masked: they never hold a credential.
CREATE TABLE mcp_activities (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  workspace_id  BIGINT UNSIGNED NOT NULL,
  user_id       BIGINT UNSIGNED NULL,                -- whose AI tool it was
  tool          VARCHAR(64) NOT NULL,
  action        ENUM('read','create','update','delete','unknown') NOT NULL,
  status        ENUM('started','done','unchanged','refused','failed') NOT NULL DEFAULT 'started',
  summary       VARCHAR(1000) NOT NULL DEFAULT '',
  client        VARCHAR(200) NOT NULL DEFAULT '',    -- what the AI tool calls itself
  detail        JSON NULL,                           -- domain.MCPActivityDetail
  duration_ms   INT UNSIGNED NULL,                   -- NULL until it is finished
  created_at    DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_mcp_activities_ws (workspace_id, id),
  CONSTRAINT fk_mcp_activity_ws   FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
  CONSTRAINT fk_mcp_activity_user FOREIGN KEY (user_id)      REFERENCES users(id)      ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- The changes made before this table existed are in the audit log, one entry per
-- request or collection.
INSERT INTO mcp_activities (workspace_id, user_id, tool, action, status, summary, detail, created_at)
SELECT a.workspace_id, u.id,
  CASE a.action WHEN 'mcp.collection.create' THEN 'create_collection' WHEN 'mcp.request.create' THEN 'create_requests'
    WHEN 'mcp.request.update' THEN 'update_request' ELSE 'delete_requests' END,
  CASE a.action WHEN 'mcp.request.update' THEN 'update' WHEN 'mcp.request.delete' THEN 'delete' ELSE 'create' END,
  'done',
  CONCAT(CASE a.action WHEN 'mcp.collection.create' THEN 'Created the collection "' WHEN 'mcp.request.create' THEN 'Added the request "'
    WHEN 'mcp.request.update' THEN 'Changed the request "' ELSE 'Deleted the request "' END,
    COALESCE(JSON_UNQUOTE(JSON_EXTRACT(a.meta, '$.name')), ''), '"'),
  JSON_OBJECT('items', JSON_ARRAY(JSON_OBJECT(
    'type', a.entity_type,
    'id', CAST(a.entity_id AS UNSIGNED),
    'name', COALESCE(JSON_UNQUOTE(JSON_EXTRACT(a.meta, '$.name')), ''),
    'method', COALESCE(JSON_UNQUOTE(JSON_EXTRACT(a.meta, '$.method')), ''),
    'outcome', CASE a.action WHEN 'mcp.request.update' THEN 'updated' WHEN 'mcp.request.delete' THEN 'deleted' ELSE 'created' END))),
  a.created_at
FROM audit_logs a
JOIN workspaces w ON w.id = a.workspace_id
LEFT JOIN users u ON u.id = a.user_id
WHERE a.action IN ('mcp.collection.create', 'mcp.request.create', 'mcp.request.update', 'mcp.request.delete')
ORDER BY a.id;
