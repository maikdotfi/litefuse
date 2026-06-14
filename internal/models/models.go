// Package models holds the data structs and all SQLite queries. This is the
// only place SQL lives.
package models

import (
	"database/sql"
)

// Store wraps the database handle and exposes all query methods.
type Store struct {
	DB *sql.DB
}

func New(db *sql.DB) *Store { return &Store{DB: db} }

// Trace is one root unit of work, upserted from a span with no parent.
type Trace struct {
	ID        string
	Name      string
	UserID    string
	SessionID string
	StartTime int64 // unix nanos
	EndTime   sql.NullInt64
	Metadata  string // JSON object
	Tags      string // JSON array
}

// Observation is a single span. A "generation" is an observation with Model set.
type Observation struct {
	ID           string
	TraceID      string
	ParentID     sql.NullString
	Type         string // 'span' | 'generation' | 'tool' | 'event'
	Name         string
	StartTime    int64 // unix nanos
	EndTime      sql.NullInt64
	Status       sql.NullString
	StatusMsg    sql.NullString
	Model        sql.NullString
	ModelParams  sql.NullString // JSON
	Input        sql.NullString // JSON/text
	Output       sql.NullString // JSON/text
	InputTokens  sql.NullInt64
	OutputTokens sql.NullInt64
	Cost         sql.NullFloat64
	Metadata     sql.NullString // JSON

	// Children is populated only by tree queries, not stored.
	Children []*Observation `json:"-"`
}

// DurationMs returns the observation latency in milliseconds, or -1 if unended.
func (o *Observation) DurationMs() float64 {
	if !o.EndTime.Valid {
		return -1
	}
	return float64(o.EndTime.Int64-o.StartTime) / 1e6
}

// DurationMs returns the trace latency in milliseconds, or -1 if unended.
func (t *Trace) DurationMs() float64 {
	if !t.EndTime.Valid {
		return -1
	}
	return float64(t.EndTime.Int64-t.StartTime) / 1e6
}
