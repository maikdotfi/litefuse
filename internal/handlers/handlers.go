// Package handlers holds the page controllers: each queries the models and
// renders an html/template. HTMX requests get a partial instead of the layout.
package handlers

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"

	"litefuse/internal/models"
)

// Handlers is the controller layer. It owns the store and the parsed templates.
type Handlers struct {
	store *models.Store
	pages map[string]*template.Template
}

// pageFiles lists the template files composing each page set. layout.html is
// always included so {{template "content"}} resolves.
var pageFiles = map[string][]string{
	"traces":    {"layout.html", "traces.html", "_rows.html"},
	"trace":     {"layout.html", "trace.html"},
	"dashboard": {"layout.html", "dashboard.html"},
}

// New parses every page template set from tmplFS (rooted at the templates dir).
func New(store *models.Store, tmplFS fs.FS) (*Handlers, error) {
	h := &Handlers{store: store, pages: map[string]*template.Template{}}
	for name, files := range pageFiles {
		t, err := template.New(name).Funcs(funcMap).ParseFS(tmplFS, files...)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", name, err)
		}
		h.pages[name] = t
	}
	return h, nil
}

// Routes registers all HTML routes (the ingest route is wired separately).
func (h *Handlers) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", h.TraceList)
	mux.HandleFunc("GET /traces/{id}", h.TraceDetail)
	mux.HandleFunc("GET /dashboard", h.Dashboard)
}

// render executes the named template within a page set. It buffers first so a
// template error becomes a 500 rather than a half-written response.
func (h *Handlers) render(w http.ResponseWriter, page, tmpl string, data any) {
	set, ok := h.pages[page]
	if !ok {
		http.Error(w, "no such page: "+page, http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := set.ExecuteTemplate(&buf, tmpl, data); err != nil {
		http.Error(w, "render: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}

// isHTMX reports whether the request came from HTMX (wants a partial).
func isHTMX(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true"
}
