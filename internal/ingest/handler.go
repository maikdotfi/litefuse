package ingest

import (
	"context"
	"io"
	"log"
	"net/http"
	"strings"

	"litefuse/internal/models"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const maxBody = 32 << 20 // 32 MiB

// Ingestor handles OTLP/HTTP trace ingestion.
type Ingestor struct {
	store   *models.Store
	pricing *Pricing
}

func NewIngestor(store *models.Store, pricing *Pricing) *Ingestor {
	return &Ingestor{store: store, pricing: pricing}
}

// Handle implements POST /v1/traces. It accepts OTLP protobuf
// (application/x-protobuf) and OTLP JSON (application/json) for curl testing.
func (in *Ingestor) Handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody))
	if err != nil {
		http.Error(w, "read body: "+err.Error(), http.StatusBadRequest)
		return
	}

	req := &coltracepb.ExportTraceServiceRequest{}
	ct := r.Header.Get("Content-Type")
	if strings.Contains(ct, "json") {
		if err := protojson.Unmarshal(body, req); err != nil {
			http.Error(w, "parse otlp json: "+err.Error(), http.StatusBadRequest)
			return
		}
	} else {
		if err := proto.Unmarshal(body, req); err != nil {
			http.Error(w, "parse otlp protobuf: "+err.Error(), http.StatusBadRequest)
			return
		}
	}

	traces, obs := MapRequest(req, in.pricing)
	if err := in.persist(r.Context(), traces, obs); err != nil {
		log.Printf("ingest persist: %v", err)
		http.Error(w, "store: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// OTLP success response: an empty ExportTraceServiceResponse.
	w.Header().Set("Content-Type", "application/x-protobuf")
	resp, _ := proto.Marshal(&coltracepb.ExportTraceServiceResponse{})
	w.WriteHeader(http.StatusOK)
	w.Write(resp)
}

// persist writes traces first (FK target), then observations.
func (in *Ingestor) persist(ctx context.Context, traces []*models.Trace, obs []*models.Observation) error {
	for _, t := range traces {
		if err := in.store.UpsertTrace(ctx, t); err != nil {
			return err
		}
	}
	for _, o := range obs {
		if err := in.store.UpsertObservation(ctx, o); err != nil {
			return err
		}
	}
	return nil
}
