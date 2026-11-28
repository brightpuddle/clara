-- Source of truth for the audit tables, consumed by sqlc. The runtime DDL in
-- audit.go must stay equivalent; TestAuditSchemaMatchesSQLC enforces that.

CREATE TABLE trigger_runs (
	id            TEXT PRIMARY KEY,
	trigger_id    TEXT NOT NULL,
	trigger_type  TEXT NOT NULL,
	status        TEXT NOT NULL,
	exit_code     INTEGER NOT NULL DEFAULT 0,
	stdout        TEXT NOT NULL DEFAULT '',
	stderr        TEXT NOT NULL DEFAULT '',
	error         TEXT NOT NULL DEFAULT '',
	event_data    TEXT NOT NULL DEFAULT '',
	started_at    INTEGER NOT NULL,
	finished_at   INTEGER NOT NULL,
	duration_ms   INTEGER NOT NULL DEFAULT 0,
	event_id      TEXT NOT NULL DEFAULT '',
	parent_run_id TEXT NOT NULL DEFAULT '',
	session_id    TEXT NOT NULL DEFAULT '',
	receipt       TEXT NOT NULL DEFAULT ''
);

CREATE TABLE tool_calls (
	id          TEXT PRIMARY KEY,
	run_id      TEXT NOT NULL DEFAULT '',
	tool_name   TEXT NOT NULL,
	input_json  TEXT NOT NULL DEFAULT '{}',
	output_json TEXT NOT NULL DEFAULT '',
	error       TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0,
	called_at   INTEGER NOT NULL
);

CREATE TABLE activity_samples (
	id           TEXT PRIMARY KEY,
	app_name     TEXT NOT NULL,
	window_title TEXT NOT NULL DEFAULT '',
	idle_secs    INTEGER NOT NULL DEFAULT 0,
	metadata     TEXT NOT NULL DEFAULT '{}',
	sampled_at   INTEGER NOT NULL
);
