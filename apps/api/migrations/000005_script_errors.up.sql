-- 000005_script_errors: how many times user hooks threw during a run (the engine's script_errors counter).
ALTER TABLE run_summaries
  ADD COLUMN script_errors BIGINT UNSIGNED NOT NULL DEFAULT 0 AFTER data_recv_bytes;
