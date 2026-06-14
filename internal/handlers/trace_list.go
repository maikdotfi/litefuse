package handlers

import (
	"net/http"
	"net/url"
	"time"

	"litefuse/internal/models"
)

// traceListData is the view model for the trace list page and its row partial.
type traceListData struct {
	Rows   []*models.TraceRow
	Next   string     // cursor for the next page, "" if last
	Filter filterView // current filter values, to repopulate the form
	QS     string     // encoded filter query string (no cursor), for load-more links
}

// filterView mirrors the filter form fields as strings.
type filterView struct {
	From, To, Model, User, Session, Status string
}

// TraceList handles GET /. Full page normally; the #rows partial under HTMX.
func (h *Handlers) TraceList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fv := filterView{
		From:    q.Get("from"),
		To:      q.Get("to"),
		Model:   q.Get("model"),
		User:    q.Get("user"),
		Session: q.Get("session"),
		Status:  q.Get("status"),
	}

	filter := models.TraceFilter{
		From:    parseTimeNanos(fv.From),
		To:      parseTimeNanos(fv.To),
		Model:   fv.Model,
		User:    fv.User,
		Session: fv.Session,
		Status:  fv.Status,
		Limit:   50,
		Cursor:  q.Get("cursor"),
	}

	rows, next, err := h.store.ListTraces(r.Context(), filter)
	if err != nil {
		http.Error(w, "query: "+err.Error(), http.StatusInternalServerError)
		return
	}

	data := traceListData{Rows: rows, Next: next, Filter: fv, QS: encodeFilterQS(fv)}
	if isHTMX(r) {
		h.render(w, "traces", "rows", data)
		return
	}
	h.render(w, "traces", "layout", data)
}

// encodeFilterQS builds the filter portion of the query string (no cursor) for
// load-more links.
func encodeFilterQS(fv filterView) string {
	v := url.Values{}
	set := func(k, val string) {
		if val != "" {
			v.Set(k, val)
		}
	}
	set("from", fv.From)
	set("to", fv.To)
	set("model", fv.Model)
	set("user", fv.User)
	set("session", fv.Session)
	set("status", fv.Status)
	return v.Encode()
}

// parseTimeNanos parses a datetime-local / date / RFC3339 string into unix
// nanos in local time, or 0 if empty/unparseable.
func parseTimeNanos(s string) int64 {
	if s == "" {
		return 0
	}
	formats := []string{
		"2006-01-02T15:04",
		"2006-01-02T15:04:05",
		"2006-01-02",
		time.RFC3339,
	}
	for _, f := range formats {
		if t, err := time.ParseInLocation(f, s, time.Local); err == nil {
			return t.UnixNano()
		}
	}
	return 0
}
