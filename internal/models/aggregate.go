package models

import (
	"context"
	"sort"
)

// Totals are the top-line dashboard numbers over a time window.
type Totals struct {
	Traces       int64
	Observations int64
	Generations  int64
	InputTokens  int64
	OutputTokens int64
	Cost         float64
}

// ModelStat is per-model usage.
type ModelStat struct {
	Model        string
	Count        int64
	InputTokens  int64
	OutputTokens int64
	Cost         float64
	AvgLatencyMs float64
}

// DayStat is per-day usage. Day is "YYYY-MM-DD" (UTC).
type DayStat struct {
	Day         string
	Traces      int64
	Generations int64
	Tokens      int64
	Cost        float64
}

// window builds a start_time BETWEEN clause for the given column. Either bound
// may be zero to leave it open.
func window(col string, from, to int64) (string, []any) {
	clause := ""
	var args []any
	if from > 0 {
		clause += " AND " + col + " >= ?"
		args = append(args, from)
	}
	if to > 0 {
		clause += " AND " + col + " <= ?"
		args = append(args, to)
	}
	return clause, args
}

// Totals returns the headline counters for traces whose start_time is in window.
func (s *Store) Totals(ctx context.Context, from, to int64) (Totals, error) {
	var tt Totals
	tc, ta := window("start_time", from, to)
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM traces WHERE 1=1`+tc, ta...).
		Scan(&tt.Traces); err != nil {
		return tt, err
	}
	oc, oa := window("start_time", from, to)
	err := s.DB.QueryRowContext(ctx, `
SELECT COUNT(*),
       COALESCE(SUM(CASE WHEN type = 'generation' THEN 1 ELSE 0 END), 0),
       COALESCE(SUM(COALESCE(input_tokens, 0)), 0),
       COALESCE(SUM(COALESCE(output_tokens, 0)), 0),
       COALESCE(SUM(COALESCE(cost, 0)), 0)
FROM observations WHERE 1=1`+oc, oa...).
		Scan(&tt.Observations, &tt.Generations, &tt.InputTokens, &tt.OutputTokens, &tt.Cost)
	return tt, err
}

// PerModel returns per-model rollups for generations in the window.
func (s *Store) PerModel(ctx context.Context, from, to int64) ([]ModelStat, error) {
	wc, wa := window("start_time", from, to)
	rows, err := s.DB.QueryContext(ctx, `
SELECT model,
       COUNT(*),
       COALESCE(SUM(COALESCE(input_tokens, 0)), 0),
       COALESCE(SUM(COALESCE(output_tokens, 0)), 0),
       COALESCE(SUM(COALESCE(cost, 0)), 0),
       COALESCE(AVG(CASE WHEN end_time IS NOT NULL THEN (end_time - start_time) / 1e6 END), 0)
FROM observations
WHERE model IS NOT NULL AND model != ''`+wc+`
GROUP BY model ORDER BY COUNT(*) DESC`, wa...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ModelStat
	for rows.Next() {
		var m ModelStat
		if err := rows.Scan(&m.Model, &m.Count, &m.InputTokens, &m.OutputTokens, &m.Cost, &m.AvgLatencyMs); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// PerDay returns per-day rollups (UTC) over the window.
func (s *Store) PerDay(ctx context.Context, from, to int64) ([]DayStat, error) {
	wc, wa := window("t.start_time", from, to)
	rows, err := s.DB.QueryContext(ctx, `
SELECT day,
       COUNT(DISTINCT trace_id) AS traces,
       SUM(gen) AS gens,
       SUM(tokens) AS tokens,
       SUM(cost) AS cost
FROM (
  SELECT t.id AS trace_id,
         strftime('%Y-%m-%d', t.start_time / 1000000000, 'unixepoch') AS day,
         CASE WHEN o.type = 'generation' THEN 1 ELSE 0 END AS gen,
         COALESCE(o.input_tokens, 0) + COALESCE(o.output_tokens, 0) AS tokens,
         COALESCE(o.cost, 0) AS cost
  FROM traces t LEFT JOIN observations o ON o.trace_id = t.id
  WHERE 1=1`+wc+`
)
GROUP BY day ORDER BY day ASC`, wa...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DayStat
	for rows.Next() {
		var d DayStat
		if err := rows.Scan(&d.Day, &d.Traces, &d.Generations, &d.Tokens, &d.Cost); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// LatencyPercentiles returns the p50 and p95 latency (ms) across completed
// generations in the window. Computed in Go since SQLite lacks percentiles.
func (s *Store) LatencyPercentiles(ctx context.Context, from, to int64) (p50, p95 float64, err error) {
	wc, wa := window("start_time", from, to)
	rows, err := s.DB.QueryContext(ctx, `
SELECT (end_time - start_time) / 1e6 AS ms
FROM observations
WHERE type = 'generation' AND end_time IS NOT NULL`+wc+`
ORDER BY ms ASC`, wa...)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	var ms []float64
	for rows.Next() {
		var v float64
		if err := rows.Scan(&v); err != nil {
			return 0, 0, err
		}
		ms = append(ms, v)
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	return percentile(ms, 0.50), percentile(ms, 0.95), nil
}

// percentile returns the p-quantile (0..1) of an already-sorted-or-unsorted
// slice using nearest-rank. Returns 0 for an empty slice.
func percentile(v []float64, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	sort.Float64s(v)
	rank := int(p * float64(len(v)))
	if rank >= len(v) {
		rank = len(v) - 1
	}
	return v[rank]
}
