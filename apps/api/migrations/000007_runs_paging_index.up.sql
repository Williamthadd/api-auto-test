-- 000007_runs_paging_index: the runs list pages and counts by workspace and kind, newest first.
ALTER TABLE runs ADD KEY idx_runs_ws_kind_id (workspace_id, kind, id);
