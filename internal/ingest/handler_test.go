package ingest_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"litefuse/internal/db"
	"litefuse/internal/ingest"
	"litefuse/internal/models"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func sampleReq() *coltracepb.ExportTraceServiceRequest {
	return &coltracepb.ExportTraceServiceRequest{
		ResourceSpans: []*tracepb.ResourceSpans{{
			ScopeSpans: []*tracepb.ScopeSpans{{
				Spans: []*tracepb.Span{{
					TraceId: []byte{9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9},
					SpanId:  []byte{7, 7, 7, 7, 7, 7, 7, 7},
					Name:    "root", StartTimeUnixNano: 1_000_000_000, EndTimeUnixNano: 2_000_000_000,
					Attributes: []*commonpb.KeyValue{
						{Key: "gen_ai.request.model", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "claude-opus-4-8"}}},
					},
				}},
			}},
		}},
	}
}

func newTestStore(t *testing.T) *models.Store {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return models.New(d)
}

func TestHandle_Protobuf(t *testing.T) {
	store := newTestStore(t)
	pricing, _ := ingest.LoadPricing("")
	in := ingest.NewIngestor(store, pricing)

	body, _ := proto.Marshal(sampleReq())
	req := httptest.NewRequest("POST", "/v1/traces", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/x-protobuf")
	rec := httptest.NewRecorder()
	in.Handle(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	rows, _, err := store.ListTraces(context.Background(), models.TraceFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].GenCount != 1 {
		t.Fatalf("expected 1 trace with 1 generation, got %+v", rows)
	}
}

func TestHandle_JSON(t *testing.T) {
	store := newTestStore(t)
	pricing, _ := ingest.LoadPricing("")
	in := ingest.NewIngestor(store, pricing)

	body, err := protojson.Marshal(sampleReq())
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/v1/traces", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	in.Handle(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	rows, _, err := store.ListTraces(context.Background(), models.TraceFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 trace, got %d", len(rows))
	}
}
