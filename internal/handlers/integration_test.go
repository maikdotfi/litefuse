package handlers_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"litefuse/internal/db"
	"litefuse/internal/handlers"
	"litefuse/internal/ingest"
	"litefuse/internal/models"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

func kvStr(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}
func kvInt(k string, v int64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: v}}}
}

func TestEndToEnd(t *testing.T) {
	dir := t.TempDir()
	database, err := db.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := models.New(database)

	pricing, _ := ingest.LoadPricing("")
	in := ingest.NewIngestor(store, pricing)

	// Ingest a trace with a root span and a generation child.
	traceID := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	rootID := []byte{1, 1, 1, 1, 1, 1, 1, 1}
	genID := []byte{2, 2, 2, 2, 2, 2, 2, 2}
	req := &coltracepb.ExportTraceServiceRequest{
		ResourceSpans: []*tracepb.ResourceSpans{{
			ScopeSpans: []*tracepb.ScopeSpans{{
				Spans: []*tracepb.Span{
					{TraceId: traceID, SpanId: rootID, Name: "pipeline",
						StartTimeUnixNano: 1_000_000_000, EndTimeUnixNano: 5_000_000_000,
						Attributes: []*commonpb.KeyValue{kvStr("langfuse.user.id", "alice")}},
					{TraceId: traceID, SpanId: genID, ParentSpanId: rootID, Name: "llm.call",
						StartTimeUnixNano: 2_000_000_000, EndTimeUnixNano: 4_000_000_000,
						Attributes: []*commonpb.KeyValue{
							kvStr("gen_ai.request.model", "gpt-4o"),
							kvInt("gen_ai.usage.input_tokens", 120),
							kvInt("gen_ai.usage.output_tokens", 80),
							kvStr("gen_ai.prompt.0.content", "hello there"),
							kvStr("gen_ai.completion.0.content", "general kenobi"),
						}},
				},
			}},
		}},
	}
	traces, obs := ingest.MapRequest(req, pricing)
	for _, tr := range traces {
		if err := store.UpsertTrace(context.Background(), tr); err != nil {
			t.Fatal(err)
		}
	}
	for _, o := range obs {
		if err := store.UpsertObservation(context.Background(), o); err != nil {
			t.Fatal(err)
		}
	}
	_ = in

	// Build handlers from the on-disk templates.
	tmplFS := os.DirFS(filepath.Join("..", "..", "web", "templates"))
	h, err := handlers.New(store, tmplFS)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	h.Routes(mux)

	get := func(path string) (int, string) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		return rec.Code, rec.Body.String()
	}

	// Trace list.
	code, body := get("/")
	if code != 200 {
		t.Fatalf("GET / = %d", code)
	}
	for _, want := range []string{"pipeline", "alice", "0102030405", "200"} { // 200 = total tokens
		if !strings.Contains(body, want) {
			t.Errorf("trace list missing %q", want)
		}
	}

	// Trace detail.
	code, body = get("/traces/0102030405060708090a0b0c0d0e0f10")
	if code != 200 {
		t.Fatalf("GET /traces/{id} = %d", code)
	}
	for _, want := range []string{"pipeline", "llm.call", "gpt-4o", "hello there", "general kenobi", "generation"} {
		if !strings.Contains(body, want) {
			t.Errorf("trace detail missing %q", want)
		}
	}

	// HTMX partial returns rows without the full layout.
	rec := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("HX-Request", "true")
	mux.ServeHTTP(rec, r)
	if strings.Contains(rec.Body.String(), "<html") {
		t.Error("HTMX partial should not include full layout")
	}
	if !strings.Contains(rec.Body.String(), "pipeline") {
		t.Error("HTMX partial missing row data")
	}

	// Dashboard (wide window so the epoch-based test data is included).
	code, body = get("/dashboard?from=1970-01-01T00:00")
	if code != 200 {
		t.Fatalf("GET /dashboard = %d", code)
	}
	for _, want := range []string{"gpt-4o", "chartdata", "Generations"} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
}
