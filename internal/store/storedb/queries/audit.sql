-- name: UpsertTriggerRun :exec
INSERT INTO trigger_runs (
	id, trigger_id, trigger_type, status, exit_code,
	stdout, stderr, error, event_data, event_id, parent_run_id, session_id, receipt,
	started_at, finished_at, duration_ms
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	status = excluded.status,
	exit_code = excluded.exit_code,
	stdout = excluded.stdout,
	stderr = excluded.stderr,
	error = excluded.error,
	event_id = CASE WHEN excluded.event_id != '' THEN excluded.event_id ELSE event_id END,
	parent_run_id = CASE WHEN excluded.parent_run_id != ''
		THEN excluded.parent_run_id ELSE parent_run_id END,
	session_id = CASE WHEN excluded.session_id != ''
		THEN excluded.session_id ELSE session_id END,
	receipt = CASE WHEN excluded.receipt != '' THEN excluded.receipt ELSE receipt END,
	finished_at = excluded.finished_at,
	duration_ms = excluded.duration_ms;

-- name: GetTriggerRun :one
SELECT * FROM trigger_runs WHERE id = ?;

-- name: ListTriggerRuns :many
SELECT * FROM trigger_runs
WHERE (CAST(sqlc.arg(trigger_id) AS TEXT) = '' OR trigger_id = sqlc.arg(trigger_id))
ORDER BY started_at DESC
LIMIT sqlc.arg(row_limit);

-- name: ListRunSummariesSince :many
SELECT id, trigger_id, trigger_type, status, exit_code, error, event_id,
	parent_run_id, session_id, receipt, started_at, finished_at, duration_ms
FROM trigger_runs
WHERE started_at >= ?
ORDER BY started_at DESC;

-- name: ListChildRuns :many
SELECT * FROM trigger_runs WHERE parent_run_id = ? ORDER BY started_at ASC;

-- name: InsertToolCall :exec
INSERT INTO tool_calls (
	id, run_id, tool_name, input_json, output_json, error, duration_ms, called_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListToolCalls :many
SELECT * FROM tool_calls
WHERE (CAST(sqlc.arg(run_id) AS TEXT) = '' OR run_id = sqlc.arg(run_id))
ORDER BY called_at DESC
LIMIT sqlc.arg(row_limit);

-- name: InsertActivitySample :exec
INSERT INTO activity_samples (id, app_name, window_title, idle_secs, metadata, sampled_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: ListActivitySamples :many
SELECT * FROM activity_samples
WHERE sampled_at >= sqlc.arg(since_ms)
ORDER BY sampled_at DESC
LIMIT sqlc.arg(row_limit);
