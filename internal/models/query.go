package models

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// TraceFilter holds the optional filters for the trace list. Zero values mean
// "no filter". From/To are unix nanos.
type TraceFilter struct {
	From    int64
	To      int64
	Model   string
	User    string
	Session string
	Status  string
	Limit   int
	Cursor  string // "<start_time>_<id>" of the last row from the previous page
}

// TraceRow is a trace plus the rollups shown in the list table.
type TraceRow struct {
	Trace
	ObsCount    int
	GenCount    int
	TotalTokens int64
	TotalCost   float64
}

// ListTraces returns a page of traces (newest first) matching the filter, plus
// the cursor to fetch the next page ("" if this is the last page).
func (s *Store) ListTraces(ctx context.Context, f TraceFilter) ([]*TraceRow, string, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}

	var where []string
	var args []any
	if f.From > 0 {
		where = append(where, "t.start_time >= ?")
		args = append(args, f.From)
	}
	if f.To > 0 {
		where = append(where, "t.start_time <= ?")
		args = append(args, f.To)
	}
	if f.User != "" {
		where = append(where, "t.user_id = ?")
		args = append(args, f.User)
	}
	if f.Session != "" {
		where = append(where, "t.session_id = ?")
		args = append(args, f.Session)
	}
	if f.Model != "" {
		where = append(where, "EXISTS (SELECT 1 FROM observations o WHERE o.trace_id = t.id AND o.model = ?)")
		args = append(args, f.Model)
	}
	if f.Status != "" {
		where = append(where, "EXISTS (SELECT 1 FROM observations o WHERE o.trace_id = t.id AND o.status = ?)")
		args = append(args, f.Status)
	}
	if f.Cursor != "" {
		ct, cid, ok := parseCursor(f.Cursor)
		if ok {
			where = append(where, "(t.start_time < ? OR (t.start_time = ? AND t.id < ?))")
			args = append(args, ct, ct, cid)
		}
	}

	q := `
SELECT t.id, t.name, t.user_id, t.session_id, t.start_time, t.end_time, t.metadata, t.tags,
       COALESCE(a.obs_count, 0), COALESCE(a.gen_count, 0),
       COALESCE(a.total_tokens, 0), COALESCE(a.total_cost, 0)
FROM traces t
LEFT JOIN (
  SELECT trace_id,
         COUNT(*) AS obs_count,
         SUM(CASE WHEN type = 'generation' THEN 1 ELSE 0 END) AS gen_count,
         SUM(COALESCE(input_tokens, 0) + COALESCE(output_tokens, 0)) AS total_tokens,
         SUM(COALESCE(cost, 0)) AS total_cost
  FROM observations GROUP BY trace_id
) a ON a.trace_id = t.id`
	if len(where) > 0 {
		q += "\nWHERE " + strings.Join(where, " AND ")
	}
	q += "\nORDER BY t.start_time DESC, t.id DESC\nLIMIT ?"
	args = append(args, limit+1) // fetch one extra to detect a next page

	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var out []*TraceRow
	for rows.Next() {
		var r TraceRow
		if err := rows.Scan(&r.ID, &r.Name, &r.UserID, &r.SessionID, &r.StartTime,
			&r.EndTime, &r.Metadata, &r.Tags, &r.ObsCount, &r.GenCount,
			&r.TotalTokens, &r.TotalCost); err != nil {
			return nil, "", err
		}
		out = append(out, &r)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	next := ""
	if len(out) > limit {
		last := out[limit-1]
		next = fmt.Sprintf("%d_%s", last.StartTime, last.ID)
		out = out[:limit]
	}
	return out, next, nil
}

func parseCursor(c string) (int64, string, bool) {
	ts, id, ok := strings.Cut(c, "_")
	if !ok {
		return 0, "", false
	}
	t, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return 0, "", false
	}
	return t, id, true
}

// GetTrace returns a single trace by id, or nil if not found.
func (s *Store) GetTrace(ctx context.Context, id string) (*Trace, error) {
	var t Trace
	err := s.DB.QueryRowContext(ctx,
		`SELECT id, name, user_id, session_id, start_time, end_time, metadata, tags
		 FROM traces WHERE id = ?`, id).
		Scan(&t.ID, &t.Name, &t.UserID, &t.SessionID, &t.StartTime, &t.EndTime, &t.Metadata, &t.Tags)
	if err != nil {
		if err.Error() == "sql: no rows in result set" {
			return nil, nil
		}
		return nil, err
	}
	return &t, nil
}

// ObservationTree returns the root observations for a trace with Children
// populated recursively, ordered by start_time. Orphans (parent not present)
// are treated as roots so nothing is hidden.
func (s *Store) ObservationTree(ctx context.Context, traceID string) ([]*Observation, error) {
	rows, err := s.DB.QueryContext(ctx, `
SELECT id, trace_id, parent_id, type, name, start_time, end_time, status, status_msg,
       model, model_params, input, output, input_tokens, output_tokens, cost, metadata
FROM observations WHERE trace_id = ? ORDER BY start_time ASC, id ASC`, traceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byID := map[string]*Observation{}
	var order []*Observation
	for rows.Next() {
		var o Observation
		if err := rows.Scan(&o.ID, &o.TraceID, &o.ParentID, &o.Type, &o.Name,
			&o.StartTime, &o.EndTime, &o.Status, &o.StatusMsg, &o.Model,
			&o.ModelParams, &o.Input, &o.Output, &o.InputTokens, &o.OutputTokens,
			&o.Cost, &o.Metadata); err != nil {
			return nil, err
		}
		byID[o.ID] = &o
		order = append(order, &o)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var roots []*Observation
	for _, o := range order {
		if o.ParentID.Valid {
			if parent, ok := byID[o.ParentID.String]; ok {
				parent.Children = append(parent.Children, o)
				continue
			}
		}
		roots = append(roots, o)
	}
	return roots, nil
}
