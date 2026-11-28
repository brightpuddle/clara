package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/cockroachdb/errors"

	"github.com/brightpuddle/clara/internal/store/storedb"
)

// TriggerRunRecord represents a persisted trigger execution.
type TriggerRunRecord struct {
	ID          string    `json:"id"`
	TriggerID   string    `json:"trigger_id"`
	TriggerType string    `json:"trigger_type"`
	Status      string    `json:"status"`
	ExitCode    int       `json:"exit_code"`
	Stdout      string    `json:"stdout"`
	Stderr      string    `json:"stderr"`
	Error       string    `json:"error"`
	EventData   string    `json:"event_data"`
	EventID     string    `json:"event_id,omitempty"`
	ParentRunID string    `json:"parent_run_id,omitempty"`
	SessionID   string    `json:"session_id,omitempty"`
	Receipt     string    `json:"receipt,omitempty"`
	StartedAt   time.Time `json:"started_at"`
	FinishedAt  time.Time `json:"finished_at"`
	DurationMs  int64     `json:"duration_ms"`
}

// ToolCallRecord represents a persisted MCP tool call invocation.
type ToolCallRecord struct {
	ID         string    `json:"id"`
	RunID      string    `json:"run_id"`
	ToolName   string    `json:"tool_name"`
	InputJSON  string    `json:"input_json"`
	OutputJSON string    `json:"output_json"`
	Error      string    `json:"error"`
	DurationMs int64     `json:"duration_ms"`
	CalledAt   time.Time `json:"called_at"`
}

// InitAuditSchema creates audit tables for trigger runs and tool interactions.
func (s *Store) initAuditSchema() error {
	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS trigger_runs (
			id           TEXT PRIMARY KEY,
			trigger_id   TEXT NOT NULL,
			trigger_type TEXT NOT NULL,
			status       TEXT NOT NULL,
			exit_code    INTEGER NOT NULL DEFAULT 0,
			stdout       TEXT NOT NULL DEFAULT '',
			stderr       TEXT NOT NULL DEFAULT '',
			error        TEXT NOT NULL DEFAULT '',
			event_data   TEXT NOT NULL DEFAULT '',
			started_at   INTEGER NOT NULL,
			finished_at  INTEGER NOT NULL,
			duration_ms  INTEGER NOT NULL DEFAULT 0
		);

		CREATE INDEX IF NOT EXISTS idx_trigger_runs_trigger_id ON trigger_runs(trigger_id);
		CREATE INDEX IF NOT EXISTS idx_trigger_runs_started_at ON trigger_runs(started_at DESC);

		CREATE TABLE IF NOT EXISTS tool_calls (
			id          TEXT PRIMARY KEY,
			run_id      TEXT NOT NULL DEFAULT '',
			tool_name   TEXT NOT NULL,
			input_json  TEXT NOT NULL DEFAULT '{}',
			output_json TEXT NOT NULL DEFAULT '',
			error       TEXT NOT NULL DEFAULT '',
			duration_ms INTEGER NOT NULL DEFAULT 0,
			called_at   INTEGER NOT NULL
		);

		CREATE INDEX IF NOT EXISTS idx_tool_calls_run_id ON tool_calls(run_id);
		CREATE INDEX IF NOT EXISTS idx_tool_calls_tool_name ON tool_calls(tool_name);
		CREATE INDEX IF NOT EXISTS idx_tool_calls_called_at ON tool_calls(called_at DESC);

		CREATE TABLE IF NOT EXISTS activity_samples (
			id          TEXT PRIMARY KEY,
			app_name    TEXT NOT NULL,
			window_title TEXT NOT NULL DEFAULT '',
			idle_secs   INTEGER NOT NULL DEFAULT 0,
			metadata    TEXT NOT NULL DEFAULT '{}',
			sampled_at  INTEGER NOT NULL
		);

		CREATE INDEX IF NOT EXISTS idx_activity_samples_app_name ON activity_samples(app_name);
		CREATE INDEX IF NOT EXISTS idx_activity_samples_sampled_at ON activity_samples(sampled_at DESC);
	`)
	if err != nil {
		return errors.Wrap(err, "create audit schema")
	}
	return s.migrateTriggerRunLinks()
}

// migrateTriggerRunLinks adds the Track I linkage columns to databases created
// before they existed.
func (s *Store) migrateTriggerRunLinks() error {
	have := map[string]bool{}
	rows, err := s.db.Query(`SELECT name FROM pragma_table_info('trigger_runs')`)
	if err != nil {
		return errors.Wrap(err, "inspect trigger_runs")
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return errors.Wrap(err, "scan trigger_runs column")
		}
		have[name] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, col := range []string{"event_id", "parent_run_id", "session_id", "receipt"} {
		if have[col] {
			continue
		}
		if _, err := s.db.Exec(
			`ALTER TABLE trigger_runs ADD COLUMN ` + col + ` TEXT NOT NULL DEFAULT ''`,
		); err != nil {
			return errors.Wrapf(err, "add trigger_runs.%s", col)
		}
	}
	_, err = s.db.Exec(
		`CREATE INDEX IF NOT EXISTS idx_trigger_runs_parent ON trigger_runs(parent_run_id)`)
	return errors.Wrap(err, "index trigger_runs.parent_run_id")
}

func triggerRunFromRow(r storedb.TriggerRun) TriggerRunRecord {
	return TriggerRunRecord{
		ID:          r.ID,
		TriggerID:   r.TriggerID,
		TriggerType: r.TriggerType,
		Status:      r.Status,
		ExitCode:    int(r.ExitCode),
		Stdout:      r.Stdout,
		Stderr:      r.Stderr,
		Error:       r.Error,
		EventData:   r.EventData,
		EventID:     r.EventID,
		ParentRunID: r.ParentRunID,
		SessionID:   r.SessionID,
		Receipt:     r.Receipt,
		StartedAt:   time.UnixMilli(r.StartedAt),
		FinishedAt:  time.UnixMilli(r.FinishedAt),
		DurationMs:  r.DurationMs,
	}
}

func triggerRunsFromRows(rows []storedb.TriggerRun) []TriggerRunRecord {
	var out []TriggerRunRecord
	for _, r := range rows {
		out = append(out, triggerRunFromRow(r))
	}
	return out
}

// RecordTriggerRun persists or updates a run record. On update, link fields and
// receipt are only overwritten by non-empty values.
func (s *Store) RecordTriggerRun(ctx context.Context, r TriggerRunRecord) error {
	err := s.queries.UpsertTriggerRun(ctx, storedb.UpsertTriggerRunParams{
		ID:          r.ID,
		TriggerID:   r.TriggerID,
		TriggerType: r.TriggerType,
		Status:      r.Status,
		ExitCode:    int64(r.ExitCode),
		Stdout:      r.Stdout,
		Stderr:      r.Stderr,
		Error:       r.Error,
		EventData:   r.EventData,
		EventID:     r.EventID,
		ParentRunID: r.ParentRunID,
		SessionID:   r.SessionID,
		Receipt:     r.Receipt,
		StartedAt:   r.StartedAt.UnixMilli(),
		FinishedAt:  r.FinishedAt.UnixMilli(),
		DurationMs:  r.DurationMs,
	})
	return errors.Wrap(err, "record trigger run")
}

// GetTriggerRun retrieves a single trigger run by ID.
func (s *Store) GetTriggerRun(ctx context.Context, id string) (*TriggerRunRecord, error) {
	row, err := s.queries.GetTriggerRun(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.Wrap(err, "get trigger run")
	}
	r := triggerRunFromRow(row)
	return &r, nil
}

// ListTriggerRuns returns recent trigger runs.
func (s *Store) ListTriggerRuns(
	ctx context.Context, limit int, triggerID string,
) ([]TriggerRunRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.queries.ListTriggerRuns(ctx, storedb.ListTriggerRunsParams{
		TriggerID: triggerID,
		RowLimit:  int64(limit),
	})
	if err != nil {
		return nil, errors.Wrap(err, "query trigger runs")
	}
	return triggerRunsFromRows(rows), nil
}

// ListRunSummariesSince returns runs started at or after since, newest first, without
// stdout, stderr or event data. Intended for health and report aggregation.
func (s *Store) ListRunSummariesSince(
	ctx context.Context, since time.Time,
) ([]TriggerRunRecord, error) {
	rows, err := s.queries.ListRunSummariesSince(ctx, since.UnixMilli())
	if err != nil {
		return nil, errors.Wrap(err, "query trigger runs")
	}
	var out []TriggerRunRecord
	for _, r := range rows {
		out = append(out, TriggerRunRecord{
			ID:          r.ID,
			TriggerID:   r.TriggerID,
			TriggerType: r.TriggerType,
			Status:      r.Status,
			ExitCode:    int(r.ExitCode),
			Error:       r.Error,
			EventID:     r.EventID,
			ParentRunID: r.ParentRunID,
			SessionID:   r.SessionID,
			Receipt:     r.Receipt,
			StartedAt:   time.UnixMilli(r.StartedAt),
			FinishedAt:  time.UnixMilli(r.FinishedAt),
			DurationMs:  r.DurationMs,
		})
	}
	return out, nil
}

// ListChildRuns returns runs started by the given parent run, oldest first.
func (s *Store) ListChildRuns(ctx context.Context, parentID string) ([]TriggerRunRecord, error) {
	rows, err := s.queries.ListChildRuns(ctx, parentID)
	if err != nil {
		return nil, errors.Wrap(err, "query trigger runs")
	}
	return triggerRunsFromRows(rows), nil
}

// RecordToolCall records an MCP tool execution.
func (s *Store) RecordToolCall(ctx context.Context, call ToolCallRecord) error {
	err := s.queries.InsertToolCall(ctx, storedb.InsertToolCallParams{
		ID:         call.ID,
		RunID:      call.RunID,
		ToolName:   call.ToolName,
		InputJson:  call.InputJSON,
		OutputJson: call.OutputJSON,
		Error:      call.Error,
		DurationMs: call.DurationMs,
		CalledAt:   call.CalledAt.UnixMilli(),
	})
	return errors.Wrap(err, "record tool call")
}

// ListToolCalls returns recent tool calls.
func (s *Store) ListToolCalls(ctx context.Context, limit int, runID string) ([]ToolCallRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.queries.ListToolCalls(ctx, storedb.ListToolCallsParams{
		RunID:    runID,
		RowLimit: int64(limit),
	})
	if err != nil {
		return nil, errors.Wrap(err, "list tool calls")
	}
	var records []ToolCallRecord
	for _, c := range rows {
		records = append(records, ToolCallRecord{
			ID:         c.ID,
			RunID:      c.RunID,
			ToolName:   c.ToolName,
			InputJSON:  c.InputJson,
			OutputJSON: c.OutputJson,
			Error:      c.Error,
			DurationMs: c.DurationMs,
			CalledAt:   time.UnixMilli(c.CalledAt),
		})
	}
	return records, nil
}

// ActivitySampleRecord represents a captured snapshot of active user activity on macOS.
type ActivitySampleRecord struct {
	ID          string    `json:"id"`
	AppName     string    `json:"app_name"`
	WindowTitle string    `json:"window_title"`
	IdleSecs    int64     `json:"idle_secs"`
	Metadata    string    `json:"metadata"`
	SampledAt   time.Time `json:"sampled_at"`
}

// RecordActivitySample persists a desktop activity sample.
func (s *Store) RecordActivitySample(ctx context.Context, sample ActivitySampleRecord) error {
	err := s.queries.InsertActivitySample(ctx, storedb.InsertActivitySampleParams{
		ID:          sample.ID,
		AppName:     sample.AppName,
		WindowTitle: sample.WindowTitle,
		IdleSecs:    sample.IdleSecs,
		Metadata:    sample.Metadata,
		SampledAt:   sample.SampledAt.UnixMilli(),
	})
	return errors.Wrap(err, "record activity sample")
}

// ListActivitySamples queries recent activity samples.
func (s *Store) ListActivitySamples(
	ctx context.Context, limit int, since time.Time,
) ([]ActivitySampleRecord, error) {
	if limit <= 0 {
		limit = 100
	}
	sinceMs := int64(0)
	if !since.IsZero() {
		sinceMs = since.UnixMilli()
	}
	rows, err := s.queries.ListActivitySamples(ctx, storedb.ListActivitySamplesParams{
		SinceMs:  sinceMs,
		RowLimit: int64(limit),
	})
	if err != nil {
		return nil, errors.Wrap(err, "list activity samples")
	}
	var records []ActivitySampleRecord
	for _, a := range rows {
		records = append(records, ActivitySampleRecord{
			ID:          a.ID,
			AppName:     a.AppName,
			WindowTitle: a.WindowTitle,
			IdleSecs:    a.IdleSecs,
			Metadata:    a.Metadata,
			SampledAt:   time.UnixMilli(a.SampledAt),
		})
	}
	return records, nil
}

// RunTrace is a run with everything linked to it: its tool calls in call order
// and the runs it started.
type RunTrace struct {
	TriggerRunRecord
	ToolCalls []ToolCallRecord   `json:"tool_calls"`
	Children  []TriggerRunRecord `json:"children"`
}

// GetRunTrace returns the run plus its tool calls and child runs, or nil if the
// run does not exist.
func (s *Store) GetRunTrace(ctx context.Context, id string) (*RunTrace, error) {
	run, err := s.GetTriggerRun(ctx, id)
	if err != nil || run == nil {
		return nil, err
	}
	calls, err := s.ListToolCalls(ctx, 1000, id)
	if err != nil {
		return nil, err
	}
	// ListToolCalls is newest-first; a trace reads oldest-first.
	for i, j := 0, len(calls)-1; i < j; i, j = i+1, j-1 {
		calls[i], calls[j] = calls[j], calls[i]
	}
	kids, err := s.ListChildRuns(ctx, id)
	if err != nil {
		return nil, err
	}
	return &RunTrace{TriggerRunRecord: *run, ToolCalls: calls, Children: kids}, nil
}
