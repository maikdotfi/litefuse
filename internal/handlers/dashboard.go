package handlers

import (
	"net/http"
	"time"

	"litefuse/internal/models"
)

// dashboardData is the view model for the dashboard page.
type dashboardData struct {
	From      string
	To        string
	Totals    models.Totals
	PerModel  []models.ModelStat
	PerDay    []models.DayStat
	P50       float64
	P95       float64
	ChartData chartData // embedded as JSON for uPlot
}

// chartData is the per-day series consumed by the client chart. X is in unix
// seconds (uPlot's expected time format).
type chartData struct {
	X      []int64   `json:"x"`
	Tokens []int64   `json:"tokens"`
	Cost   []float64 `json:"cost"`
}

// Dashboard handles GET /dashboard. The window defaults to the last 30 days
// and can be overridden with from/to query params.
func (h *Handlers) Dashboard(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fromS, toS := q.Get("from"), q.Get("to")
	from := parseTimeNanos(fromS)
	to := parseTimeNanos(toS)
	if from == 0 && fromS == "" {
		from = time.Now().AddDate(0, 0, -30).UnixNano()
	}

	ctx := r.Context()
	totals, err := h.store.Totals(ctx, from, to)
	if err != nil {
		http.Error(w, "query: "+err.Error(), http.StatusInternalServerError)
		return
	}
	perModel, err := h.store.PerModel(ctx, from, to)
	if err != nil {
		http.Error(w, "query: "+err.Error(), http.StatusInternalServerError)
		return
	}
	perDay, err := h.store.PerDay(ctx, from, to)
	if err != nil {
		http.Error(w, "query: "+err.Error(), http.StatusInternalServerError)
		return
	}
	p50, p95, err := h.store.LatencyPercentiles(ctx, from, to)
	if err != nil {
		http.Error(w, "query: "+err.Error(), http.StatusInternalServerError)
		return
	}

	cd := chartData{}
	for _, d := range perDay {
		if t, err := time.ParseInLocation("2006-01-02", d.Day, time.UTC); err == nil {
			cd.X = append(cd.X, t.Unix())
		} else {
			cd.X = append(cd.X, 0)
		}
		cd.Tokens = append(cd.Tokens, d.Tokens)
		cd.Cost = append(cd.Cost, d.Cost)
	}

	h.render(w, "dashboard", "layout", dashboardData{
		From: fromS, To: toS,
		Totals: totals, PerModel: perModel, PerDay: perDay,
		P50: p50, P95: p95, ChartData: cd,
	})
}
