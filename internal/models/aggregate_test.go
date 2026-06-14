package models_test

import (
	"context"
	"path/filepath"
	"testing"

	"litefuse/internal/db"
	"litefuse/internal/models"
)

// Aggregates must not error on an empty database (SUM over zero rows is NULL).
func TestAggregatesEmptyDB(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "empty.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := models.New(d)
	ctx := context.Background()

	if _, err := s.Totals(ctx, 0, 0); err != nil {
		t.Errorf("Totals: %v", err)
	}
	if _, err := s.PerModel(ctx, 0, 0); err != nil {
		t.Errorf("PerModel: %v", err)
	}
	if _, err := s.PerDay(ctx, 0, 0); err != nil {
		t.Errorf("PerDay: %v", err)
	}
	if _, _, err := s.LatencyPercentiles(ctx, 0, 0); err != nil {
		t.Errorf("LatencyPercentiles: %v", err)
	}
	if _, _, err := s.ListTraces(ctx, models.TraceFilter{}); err != nil {
		t.Errorf("ListTraces: %v", err)
	}
}
