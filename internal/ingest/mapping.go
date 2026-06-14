package ingest

import (
	"database/sql"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"litefuse/internal/models"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

// Attribute keys we recognise (OpenLLMetry / Langfuse conventions).
const (
	attrModel        = "gen_ai.request.model"
	attrToolName     = "gen_ai.tool.name"
	attrInputTokens  = "gen_ai.usage.input_tokens"
	attrOutputTokens = "gen_ai.usage.output_tokens"
	attrCost         = "gen_ai.usage.cost"
	prefixRequest    = "gen_ai.request."
	prefixPrompt     = "gen_ai.prompt."
	prefixCompletion = "gen_ai.completion."
)

// MapRequest converts a decoded OTLP export request into trace and observation
// rows. Traces are returned keyed for upsert-before-observations (FK order).
func MapRequest(req *coltracepb.ExportTraceServiceRequest, pricing *Pricing) ([]*models.Trace, []*models.Observation) {
	traces := map[string]*models.Trace{}
	var obs []*models.Observation

	ensureTrace := func(id string, start int64) *models.Trace {
		t, ok := traces[id]
		if !ok {
			t = &models.Trace{ID: id, StartTime: start}
			traces[id] = t
		}
		if start < t.StartTime {
			t.StartTime = start
		}
		return t
	}

	for _, rs := range req.GetResourceSpans() {
		resAttrs := flatten(rs.GetResource().GetAttributes())
		for _, ss := range rs.GetScopeSpans() {
			for _, span := range ss.GetSpans() {
				traceID := hexID(span.GetTraceId())
				if traceID == "" {
					continue
				}
				start := int64(span.GetStartTimeUnixNano())
				o := mapSpan(span, pricing)
				obs = append(obs, o)

				t := ensureTrace(traceID, start)
				if end := int64(span.GetEndTimeUnixNano()); end > 0 {
					if !t.EndTime.Valid || end > t.EndTime.Int64 {
						t.EndTime = sql.NullInt64{Int64: end, Valid: true}
					}
				}
				// Root span (no parent) supplies the trace's identity.
				if len(span.GetParentSpanId()) == 0 {
					applyTraceIdentity(t, span, resAttrs)
				}
			}
		}
	}

	out := make([]*models.Trace, 0, len(traces))
	for _, t := range traces {
		out = append(out, t)
	}
	return out, obs
}

// mapSpan converts a single span into an Observation.
func mapSpan(span *tracepb.Span, pricing *Pricing) *models.Observation {
	a := flatten(span.GetAttributes())
	consumed := map[string]bool{}

	o := &models.Observation{
		ID:        hexID(span.GetSpanId()),
		TraceID:   hexID(span.GetTraceId()),
		Name:      span.GetName(),
		StartTime: int64(span.GetStartTimeUnixNano()),
	}
	if pid := hexID(span.GetParentSpanId()); pid != "" {
		o.ParentID = sql.NullString{String: pid, Valid: true}
	}
	if end := int64(span.GetEndTimeUnixNano()); end > 0 {
		o.EndTime = sql.NullInt64{Int64: end, Valid: true}
	}

	// Status.
	switch span.GetStatus().GetCode() {
	case tracepb.Status_STATUS_CODE_OK:
		o.Status = sql.NullString{String: "ok", Valid: true}
	case tracepb.Status_STATUS_CODE_ERROR:
		o.Status = sql.NullString{String: "error", Valid: true}
	}
	if msg := span.GetStatus().GetMessage(); msg != "" {
		o.StatusMsg = sql.NullString{String: msg, Valid: true}
	}

	// Type + model.
	model := a.str(attrModel)
	switch {
	case model != "":
		o.Type = "generation"
		o.Model = sql.NullString{String: model, Valid: true}
		consumed[attrModel] = true
	case a.str(attrToolName) != "":
		o.Type = "tool"
		consumed[attrToolName] = true
	default:
		o.Type = "span"
	}

	// Tokens.
	if v, ok := a.int64(attrInputTokens); ok {
		o.InputTokens = sql.NullInt64{Int64: v, Valid: true}
		consumed[attrInputTokens] = true
	}
	if v, ok := a.int64(attrOutputTokens); ok {
		o.OutputTokens = sql.NullInt64{Int64: v, Valid: true}
		consumed[attrOutputTokens] = true
	}

	// Cost: prefer an explicit attribute, else compute from pricing.
	if v, ok := a.float64(attrCost); ok {
		o.Cost = sql.NullFloat64{Float64: v, Valid: true}
		consumed[attrCost] = true
	} else if model != "" {
		if c, ok := pricing.Cost(model, o.InputTokens.Int64, o.OutputTokens.Int64); ok {
			o.Cost = sql.NullFloat64{Float64: c, Valid: true}
		}
	}

	// model_params from gen_ai.request.* (excluding the model itself).
	params := map[string]any{}
	for k, v := range a {
		if strings.HasPrefix(k, prefixRequest) && k != attrModel {
			params[strings.TrimPrefix(k, prefixRequest)] = v
			consumed[k] = true
		}
	}
	if len(params) > 0 {
		o.ModelParams = jsonNullString(params)
	}

	// input / output from OpenLLMetry indexed messages.
	if msgs := collectMessages(a, prefixPrompt, consumed); msgs != nil {
		o.Input = jsonNullString(msgs)
	}
	if msgs := collectMessages(a, prefixCompletion, consumed); msgs != nil {
		o.Output = jsonNullString(msgs)
	}

	// Anything left over is preserved as metadata so nothing is lost.
	meta := map[string]any{}
	for k, v := range a {
		if !consumed[k] && !isTraceLevelKey(k) {
			meta[k] = v
		}
	}
	if len(meta) > 0 {
		o.Metadata = jsonNullString(meta)
	}

	return o
}

// collectMessages reconstructs OpenLLMetry indexed message arrays such as
// gen_ai.prompt.0.role / gen_ai.prompt.0.content into an ordered []map. Returns
// nil when no keys match. Consumed keys are recorded.
func collectMessages(a attrs, prefix string, consumed map[string]bool) []map[string]any {
	byIdx := map[int]map[string]any{}
	for k, v := range a {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		rest := strings.TrimPrefix(k, prefix)
		idxStr, field, ok := strings.Cut(rest, ".")
		if !ok {
			// e.g. gen_ai.prompt = "raw text"; index it under 0/content.
			idxStr, field = "0", "content"
		}
		idx, err := strconv.Atoi(idxStr)
		if err != nil {
			continue
		}
		m := byIdx[idx]
		if m == nil {
			m = map[string]any{}
			byIdx[idx] = m
		}
		m[field] = v
		consumed[k] = true
	}
	if len(byIdx) == 0 {
		return nil
	}
	idxs := make([]int, 0, len(byIdx))
	for i := range byIdx {
		idxs = append(idxs, i)
	}
	sort.Ints(idxs)
	out := make([]map[string]any, 0, len(idxs))
	for _, i := range idxs {
		out = append(out, byIdx[i])
	}
	return out
}

// applyTraceIdentity fills user/session/name/tags/metadata on a trace from its
// root span (with resource attributes as fallback for user/session).
func applyTraceIdentity(t *models.Trace, span *tracepb.Span, resAttrs attrs) {
	a := flatten(span.GetAttributes())
	if t.Name == "" {
		t.Name = span.GetName()
	}
	if u := a.firstStr("langfuse.user.id", "user.id"); u != "" {
		t.UserID = u
	} else if u := resAttrs.firstStr("langfuse.user.id", "user.id"); u != "" {
		t.UserID = u
	}
	if s := a.firstStr("langfuse.session.id", "session.id"); s != "" {
		t.SessionID = s
	} else if s := resAttrs.firstStr("langfuse.session.id", "session.id"); s != "" {
		t.SessionID = s
	}

	// Tags: an array attribute, or comma-separated string.
	if raw, ok := a["langfuse.trace.tags"]; ok {
		t.Tags = tagsJSON(raw)
	} else if raw, ok := a["langfuse.tags"]; ok {
		t.Tags = tagsJSON(raw)
	}

	// Trace metadata: resource attributes give useful context (service name etc.).
	if len(resAttrs) > 0 {
		t.Metadata = jsonString(map[string]any(resAttrs))
	}
}

// isTraceLevelKey reports keys that belong to the trace, not the observation,
// so they are not duplicated into observation metadata.
func isTraceLevelKey(k string) bool {
	switch k {
	case "langfuse.user.id", "user.id", "langfuse.session.id", "session.id",
		"langfuse.trace.tags", "langfuse.tags":
		return true
	}
	return false
}

func tagsJSON(raw any) string {
	switch v := raw.(type) {
	case []any:
		return jsonString(v)
	case string:
		parts := strings.Split(v, ",")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		return jsonString(parts)
	default:
		return ""
	}
}

func jsonString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func jsonNullString(v any) sql.NullString {
	s := jsonString(v)
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}
