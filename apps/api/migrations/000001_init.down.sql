-- Reverse of 000001_init: drop in reverse dependency order.
DROP TABLE IF EXISTS audit_logs;
DROP TABLE IF EXISTS run_metrics;
DROP TABLE IF EXISTS run_summaries;
DROP TABLE IF EXISTS runs;
DROP TABLE IF EXISTS load_profiles;
DROP TABLE IF EXISTS requests;
DROP TABLE IF EXISTS collections;
DROP TABLE IF EXISTS environment_variables;
DROP TABLE IF EXISTS environments;
DROP TABLE IF EXISTS auth_profiles;
DROP TABLE IF EXISTS secrets;
DROP TABLE IF EXISTS target_allowlist;
DROP TABLE IF EXISTS workspace_quotas;
DROP TABLE IF EXISTS workspace_members;
DROP TABLE IF EXISTS workspaces;
DROP TABLE IF EXISTS users;
