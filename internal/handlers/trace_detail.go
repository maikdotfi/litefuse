package handlers

import (
	"net/http"

	"litefuse/internal/models"
)

// traceDetailData is the view model for the trace detail page.
type traceDetailData struct {
	Trace  *models.Trace
	Roots  []*models.Observation
	Rollup rollup
}

// rollup holds the header totals computed across all observations in the trace.
type rollup struct {
	Observations int
	Generations  int
	InputTokens  int64
	OutputTokens int64
	TotalTokens  int64
	Cost         float64
}

// TraceDetail handles GET /traces/{id}.
func (h *Handlers) TraceDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	tr, err := h.store.GetTrace(r.Context(), id)
	if err != nil {
		http.Error(w, "query: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if tr == nil {
		http.NotFound(w, r)
		return
	}
	roots, err := h.store.ObservationTree(r.Context(), id)
	if err != nil {
		http.Error(w, "query: "+err.Error(), http.StatusInternalServerError)
		return
	}

	var rl rollup
	var walk func(o *models.Observation)
	walk = func(o *models.Observation) {
		rl.Observations++
		if o.Type == "generation" {
			rl.Generations++
		}
		if o.InputTokens.Valid {
			rl.InputTokens += o.InputTokens.Int64
		}
		if o.OutputTokens.Valid {
			rl.OutputTokens += o.OutputTokens.Int64
		}
		if o.Cost.Valid {
			rl.Cost += o.Cost.Float64
		}
		for _, c := range o.Children {
			walk(c)
		}
	}
	for _, o := range roots {
		walk(o)
	}
	rl.TotalTokens = rl.InputTokens + rl.OutputTokens

	h.render(w, "trace", "layout", traceDetailData{Trace: tr, Roots: roots, Rollup: rl})
}
