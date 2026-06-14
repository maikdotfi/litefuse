// Package demo seeds the store with realistic synthetic traces so the UI can be
// demoed without wiring up a real OTLP exporter. It writes through the normal
// models API (UpsertTrace/UpsertObservation), so it exercises the same paths
// ingestion does. IDs are derived from a fixed RNG seed, so re-running --demo
// refreshes timestamps in place instead of piling up duplicate rows.
package demo

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/rand"
	"time"

	"litefuse/internal/models"
)

// built-in pricing (per 1k tokens, input/output) mirroring pricing.example.json
// so demo costs are populated even without a --pricing file.
var prices = map[string][2]float64{
	"claude-opus-4-8":   {5.0, 25.0},
	"claude-sonnet-4-6": {3.0, 15.0},
	"claude-haiku-4-5":  {0.8, 4.0},
	"gpt-4o":            {2.5, 10.0},
	"gpt-4o-mini":       {0.15, 0.6},
}

var models_ = []string{"claude-opus-4-8", "claude-sonnet-4-6", "claude-haiku-4-5", "gpt-4o", "gpt-4o-mini"}

var users = []string{"u_alice", "u_bob", "u_carol", "u_dave", "u_erin"}

var sessions = []string{"sess-7f3a", "sess-7f3a", "sess-91cd", "sess-91cd", "sess-22be", "sess-d40e", "sess-1a99"}

// node is a builder-side observation, possibly with children.
type node struct {
	typ      string // span | generation | tool | event
	name     string
	model    string // generation only; "" => not a generation
	input    any
	output   any
	params   map[string]any
	meta     map[string]any
	durMs    int
	inTok    int
	outTok   int
	fail     bool
	failMsg  string
	children []node
}

// scenario returns a human label, trace tags, and a root node for a kind of run.
type scenario func(rng *rand.Rand, model string) (name string, tags []string, root node)

var scenarios = []scenario{scnRAG, scnCodeReview, scnSQLAgent, scnSummarize, scnResearch, scnDraftEmail}

// Seed inserts a fixed catalogue of synthetic traces ending no later than now,
// spread across the past `days` days. Returns the number of traces written.
func Seed(ctx context.Context, store *models.Store, count, days int) (int, error) {
	rng := rand.New(rand.NewSource(42))
	now := time.Now()

	for i := range count {
		scn := scenarios[rng.Intn(len(scenarios))]
		model := models_[rng.Intn(len(models_))]
		name, tags, root := scn(rng, model)

		// Anchor each trace at a random point in the window, but always in the past.
		offset := time.Duration(rng.Int63n(int64(time.Duration(days) * 24 * time.Hour)))
		start := now.Add(-offset).Add(-time.Duration(rng.Intn(3000)) * time.Millisecond)
		startNanos := start.UnixNano()

		traceID := hexID(rng, 32)
		userID := users[rng.Intn(len(users))]
		sessionID := sessions[rng.Intn(len(sessions))]

		tagsJSON, _ := json.Marshal(tags)
		metaJSON, _ := json.Marshal(map[string]any{
			"env":         "demo",
			"region":      []string{"us-east-1", "eu-west-1", "ap-south-1"}[rng.Intn(3)],
			"app.version": fmt.Sprintf("1.%d.%d", rng.Intn(5), rng.Intn(9)),
		})
		tr := &models.Trace{
			ID:        traceID,
			Name:      name,
			UserID:    userID,
			SessionID: sessionID,
			StartTime: startNanos,
			EndTime:   sql.NullInt64{Int64: startNanos, Valid: true},
			Metadata:  string(metaJSON),
			Tags:      string(tagsJSON),
		}
		// Trace must exist before its observations (FK), so write it first, then
		// the tree, then re-upsert with the true end time (UpsertTrace keeps MAX).
		if err := store.UpsertTrace(ctx, tr); err != nil {
			return i, err
		}
		endNanos, err := insert(ctx, store, rng, traceID, sql.NullString{}, root, startNanos)
		if err != nil {
			return i, err
		}
		tr.EndTime = sql.NullInt64{Int64: endNanos, Valid: true}
		if err := store.UpsertTrace(ctx, tr); err != nil {
			return i, err
		}
	}
	return count, nil
}

// insert writes a node (and its subtree) sequentially starting at `start`
// nanos, returning the subtree's end time.
func insert(ctx context.Context, store *models.Store, rng *rand.Rand, traceID string, parent sql.NullString, n node, start int64) (int64, error) {
	id := hexID(rng, 16)
	cursor := start

	// Lay children sequentially inside this span, after a small lead-in.
	childStart := start + msNanos(15)
	cursor = childStart
	var kidEnds int64 = childStart
	for _, c := range n.children {
		end, err := insert(ctx, store, rng, traceID, sql.NullString{String: id, Valid: true}, c, cursor)
		if err != nil {
			return 0, err
		}
		cursor = end + msNanos(5+rng.Intn(40))
		kidEnds = cursor
	}

	// This span's own end: its declared duration, but never before its children finish.
	end := start + msNanos(n.durMs)
	if kidEnds > end {
		end = kidEnds + msNanos(10)
	}

	obs := &models.Observation{
		ID:        id,
		TraceID:   traceID,
		ParentID:  parent,
		Type:      n.typ,
		Name:      n.name,
		StartTime: start,
		EndTime:   sql.NullInt64{Int64: end, Valid: true},
	}
	if n.fail {
		obs.Status = sql.NullString{String: "error", Valid: true}
		obs.StatusMsg = sql.NullString{String: n.failMsg, Valid: true}
	} else {
		obs.Status = sql.NullString{String: "ok", Valid: true}
	}
	if n.model != "" {
		obs.Model = sql.NullString{String: n.model, Valid: true}
		obs.InputTokens = sql.NullInt64{Int64: int64(n.inTok), Valid: true}
		obs.OutputTokens = sql.NullInt64{Int64: int64(n.outTok), Valid: true}
		if p, ok := prices[n.model]; ok {
			cost := float64(n.inTok)/1000*p[0] + float64(n.outTok)/1000*p[1]
			obs.Cost = sql.NullFloat64{Float64: cost, Valid: true}
		}
	}
	if n.params != nil {
		obs.ModelParams = jsonNull(n.params)
	}
	if n.input != nil {
		obs.Input = jsonNull(n.input)
	}
	if n.output != nil {
		obs.Output = jsonNull(n.output)
	}
	if n.meta != nil {
		obs.Metadata = jsonNull(n.meta)
	}

	if err := store.UpsertObservation(ctx, obs); err != nil {
		return 0, err
	}
	return end, nil
}

// --- scenarios -------------------------------------------------------------

func scnRAG(rng *rand.Rand, model string) (string, []string, node) {
	q := pick(rng, "How do I rotate my API keys?", "What's your refund policy?", "Why is my deploy stuck?", "Does the Pro plan include SSO?")
	fail := rng.Float64() < 0.12
	root := node{typ: "span", name: "support-bot.answer", durMs: 0, meta: map[string]any{"channel": "web-widget"}, children: []node{
		{typ: "generation", name: "classify-intent", model: "claude-haiku-4-5", durMs: 320,
			inTok: 210, outTok: 24,
			params: map[string]any{"temperature": 0, "max_tokens": 64},
			input:  msgs("Classify the user's intent.", q),
			output: js(`{"intent":"account.security","confidence":0.94}`)},
		{typ: "tool", name: "vector-search", durMs: 140,
			input:  js(fmt.Sprintf(`{"query":%q,"top_k":4}`, q)),
			output: js(`{"hits":[{"doc":"docs/security/keys.md","score":0.88},{"doc":"docs/account/sso.md","score":0.71}]}`)},
		{typ: "generation", name: "synthesize-answer", model: model, durMs: 600 + rng.Intn(2200),
			inTok: 1400 + rng.Intn(900), outTok: 180 + rng.Intn(300),
			params: map[string]any{"temperature": 0.3, "top_p": 0.95, "max_tokens": 800},
			input:  msgs("Answer using the retrieved context. Cite docs.", q),
			output: pick(rng, "You can rotate keys under Settings → API Keys → Rotate. The old key stays valid for 24h.", "Refunds are available within 30 days of purchase, prorated for annual plans."),
			fail:   fail, failMsg: ternary(fail, "upstream 529 overloaded", "")},
	}}
	return "RAG support answer", []string{"support", "rag", "production"}, root
}

func scnCodeReview(rng *rand.Rand, model string) (string, []string, node) {
	root := node{typ: "span", name: "review-agent.run", meta: map[string]any{"pr": rng.Intn(900) + 100, "repo": "acme/api"}, children: []node{
		{typ: "generation", name: "plan-review", model: model, durMs: 800 + rng.Intn(1500),
			inTok: 2200, outTok: 140,
			params: map[string]any{"temperature": 0.2, "max_tokens": 512},
			input:  msgs("Review this diff for correctness and style.", "diff --git a/auth.go ... +func Login(...)"),
			output: js(`{"checks":["run_tests","grep_secrets"],"focus":"auth.go"}`)},
		{typ: "tool", name: "run_tests", durMs: 400 + rng.Intn(600),
			input:  js(`{"cmd":"go test ./..."}`),
			output: js(`{"pass":true,"packages":12,"duration_s":4.1}`)},
		{typ: "generation", name: "write-review", model: model, durMs: 700 + rng.Intn(1800),
			inTok: 2600, outTok: 320 + rng.Intn(200),
			params: map[string]any{"temperature": 0.4, "max_tokens": 1024},
			input:  msgs("Summarize findings as PR comments.", "tests pass; check error handling"),
			output: "2 nits, 1 blocking: Login() ignores the bcrypt error. Suggest wrapping and returning early."},
		{typ: "event", name: "comment-posted", durMs: 30, meta: map[string]any{"github.comment_id": rng.Intn(99999)}},
	}}
	return "Code review agent", []string{"ci", "agent", "code-review"}, root
}

func scnSQLAgent(rng *rand.Rand, model string) (string, []string, node) {
	fail := rng.Float64() < 0.15
	root := node{typ: "span", name: "analytics.nl2sql", children: []node{
		{typ: "generation", name: "generate-sql", model: model, durMs: 500 + rng.Intn(1400),
			inTok: 900, outTok: 90,
			params: map[string]any{"temperature": 0, "max_tokens": 256},
			input:  msgs("Translate to SQL over the orders schema.", "top 5 customers by revenue last quarter"),
			output: js(`{"sql":"SELECT customer_id, SUM(total) r FROM orders WHERE ts >= ? GROUP BY 1 ORDER BY r DESC LIMIT 5"}`)},
		{typ: "tool", name: "sql_query", durMs: 90 + rng.Intn(300),
			input:  js(`{"sql":"SELECT customer_id, SUM(total) ..."}`),
			output: ternary(fail, "", `{"rows":5,"sample":[{"customer_id":"c_88","r":48210.5}]}`),
			fail:   fail, failMsg: ternary(fail, "syntax error near 'GROUP': ambiguous column", "")},
		{typ: "generation", name: "explain-result", model: "claude-haiku-4-5", durMs: 300 + rng.Intn(500),
			inTok: 420, outTok: 110,
			input:  msgs("Explain the query result to a non-technical user.", "5 rows"),
			output: "Your top customer last quarter was c_88 at $48.2k, followed by four others between $30k–$45k."},
	}}
	return "NL→SQL analytics", []string{"analytics", "sql", "agent"}, root
}

func scnSummarize(rng *rand.Rand, model string) (string, []string, node) {
	root := node{typ: "span", name: "doc.summarize", children: []node{
		{typ: "generation", name: "summarize", model: model, durMs: 900 + rng.Intn(2600),
			inTok: 6000 + rng.Intn(8000), outTok: 250 + rng.Intn(400),
			params: map[string]any{"temperature": 0.5, "max_tokens": 1024, "top_p": 0.9},
			input:  msgs("Summarize this 40-page contract into 5 bullet points.", "[document: master_services_agreement.pdf]"),
			output: "• 12-month term, auto-renews.\n• Net-30 payment.\n• Mutual NDA, 3-year survival.\n• Liability capped at fees paid.\n• Either party may terminate for cause with 30 days notice."},
	}}
	return "Document summarization", []string{"summarization", "batch"}, root
}

func scnResearch(rng *rand.Rand, model string) (string, []string, node) {
	root := node{typ: "span", name: "research-agent.investigate", meta: map[string]any{"max_steps": 6}, children: []node{
		{typ: "generation", name: "plan", model: model, durMs: 700 + rng.Intn(1200),
			inTok: 800, outTok: 130,
			input:  msgs("Research the question and plan tool calls.", "Compare uPlot vs Chart.js for bundle size"),
			output: js(`{"steps":["web_search","fetch","web_search"]}`)},
		{typ: "tool", name: "web_search", durMs: 220, input: js(`{"q":"uPlot bundle size kb"}`), output: js(`{"results":3}`)},
		{typ: "tool", name: "fetch_page", durMs: 380, input: js(`{"url":"https://github.com/leeoniya/uPlot"}`), output: js(`{"status":200,"bytes":48213}`)},
		{typ: "generation", name: "synthesize", model: model, durMs: 800 + rng.Intn(1600),
			inTok: 3200, outTok: 280,
			params: map[string]any{"temperature": 0.4, "max_tokens": 900},
			input:  msgs("Write the final comparison.", "uPlot ~40kb, Chart.js ~200kb"),
			output: "uPlot is ~40KB minified vs Chart.js ~200KB. uPlot wins on size and time-series perf; Chart.js wins on chart variety and ergonomics."},
	}}
	return "Web research agent", []string{"research", "agent", "tools"}, root
}

func scnDraftEmail(rng *rand.Rand, model string) (string, []string, node) {
	root := node{typ: "span", name: "assistant.draft_email", children: []node{
		{typ: "generation", name: "draft", model: model, durMs: 400 + rng.Intn(1100),
			inTok: 350, outTok: 160,
			params: map[string]any{"temperature": 0.7, "max_tokens": 400},
			input:  msgs("Draft a polite follow-up email.", "Following up on the invoice from last week"),
			output: "Subject: Quick follow-up on invoice #4471\n\nHi Jordan, just circling back on the invoice sent last Tuesday — let me know if you need anything from our side. Thanks!"},
		{typ: "event", name: "draft-shown-to-user", durMs: 5},
	}}
	return "Email drafting", []string{"assistant", "email"}, root
}

// --- helpers ---------------------------------------------------------------

func msgs(system, user string) any {
	return []map[string]string{{"role": "system", "content": system}, {"role": "user", "content": user}}
}

// js wraps a raw JSON string so it round-trips as structured JSON in the panel.
func js(raw string) any { return json.RawMessage(raw) }

func jsonNull(v any) sql.NullString {
	b, err := json.Marshal(v)
	if err != nil {
		return sql.NullString{}
	}
	return sql.NullString{String: string(b), Valid: true}
}

func hexID(rng *rand.Rand, n int) string {
	const h = "0123456789abcdef"
	b := make([]byte, n)
	for i := range b {
		b[i] = h[rng.Intn(16)]
	}
	return string(b)
}

func msNanos(ms int) int64 { return int64(ms) * int64(time.Millisecond) }

func pick(rng *rand.Rand, opts ...string) string { return opts[rng.Intn(len(opts))] }

func ternary(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
