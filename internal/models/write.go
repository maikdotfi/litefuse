package models

import "context"

// UpsertTrace inserts or merges a trace row. Spans can arrive out of order and
// across batches, so on conflict we keep the earliest start, the latest end,
// and prefer non-empty values for the descriptive columns.
func (s *Store) UpsertTrace(ctx context.Context, t *Trace) error {
	const q = `
INSERT INTO traces (id, name, user_id, session_id, start_time, end_time, metadata, tags)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  name       = COALESCE(NULLIF(excluded.name, ''), traces.name),
  user_id    = COALESCE(NULLIF(excluded.user_id, ''), traces.user_id),
  session_id = COALESCE(NULLIF(excluded.session_id, ''), traces.session_id),
  start_time = MIN(traces.start_time, excluded.start_time),
  end_time   = MAX(COALESCE(traces.end_time, 0), COALESCE(excluded.end_time, 0)),
  metadata   = COALESCE(NULLIF(excluded.metadata, ''), traces.metadata),
  tags       = COALESCE(NULLIF(excluded.tags, ''), traces.tags)`
	_, err := s.DB.ExecContext(ctx, q, t.ID, t.Name, t.UserID, t.SessionID,
		t.StartTime, t.EndTime, t.Metadata, t.Tags)
	return err
}

// UpsertObservation inserts or fully replaces an observation row (idempotent
// re-ingest of the same span id).
func (s *Store) UpsertObservation(ctx context.Context, o *Observation) error {
	const q = `
INSERT INTO observations (
  id, trace_id, parent_id, type, name, start_time, end_time, status, status_msg,
  model, model_params, input, output, input_tokens, output_tokens, cost, metadata)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  trace_id=excluded.trace_id, parent_id=excluded.parent_id, type=excluded.type,
  name=excluded.name, start_time=excluded.start_time, end_time=excluded.end_time,
  status=excluded.status, status_msg=excluded.status_msg, model=excluded.model,
  model_params=excluded.model_params, input=excluded.input, output=excluded.output,
  input_tokens=excluded.input_tokens, output_tokens=excluded.output_tokens,
  cost=excluded.cost, metadata=excluded.metadata`
	_, err := s.DB.ExecContext(ctx, q,
		o.ID, o.TraceID, o.ParentID, o.Type, o.Name, o.StartTime, o.EndTime,
		o.Status, o.StatusMsg, o.Model, o.ModelParams, o.Input, o.Output,
		o.InputTokens, o.OutputTokens, o.Cost, o.Metadata)
	return err
}

// PruneOlderThan deletes traces (and their observations) whose start_time is
// before the given unix-nanos cutoff. Returns the number of traces removed.
func (s *Store) PruneOlderThan(ctx context.Context, cutoffNanos int64) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM observations WHERE trace_id IN (SELECT id FROM traces WHERE start_time < ?)`,
		cutoffNanos); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM traces WHERE start_time < ?`, cutoffNanos)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}
