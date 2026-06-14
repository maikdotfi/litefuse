# Build Spec: Lightweight LLM Observability (Go + SQLite, MVC)

One standalone Go binary. OTLP in, SQLite store, server-rendered HTML out.
No JSON API, no embeddable library, no future-proofing. Numbers first. Get it done.

## Principles
- **Single static binary.** `go build` → one executable, assets embedded.
- **SQLite (WAL) only.** No external services.
- **OTLP/HTTP ingest only.** The OpenTelemetry SDK is the client — we write zero client SDKs.
- **Server-rendered HTML (`html/template` + HTMX). No API layer** — handlers query the store and
  render templates directly.
- **Standalone only.** No library/exporter mode, no second entry path, no "bolt onto X later."
- **MVC:** models = structs + queries, views = templates, controllers = handlers.
- **Numbers first:** tables everywhere; charts (if any) are fed by data embedded in the page, not fetched.

## Stack
Go 1.22+ · `modernc.org/sqlite` (pure Go, static binary) · `go.opentelemetry.io/proto/otlp` (ingest
parsing) · `html/template` · HTMX (vendored) · optional uPlot · `embed.FS` for templates + static.

## Data Model (SQLite, WAL) — single observations table
A "generation" is just an observation with `model` populated.

```sql
CREATE TABLE traces (
  id          TEXT PRIMARY KEY,     -- OTel trace id (hex)
  name        TEXT,
  user_id     TEXT,
  session_id  TEXT,
  start_time  INTEGER NOT NULL,     -- unix nanos
  end_time    INTEGER,
  metadata    TEXT,                 -- JSON
  tags        TEXT                  -- JSON array
);

CREATE TABLE observations (
  id            TEXT PRIMARY KEY,   -- OTel span id
  trace_id      TEXT NOT NULL REFERENCES traces(id),
  parent_id     TEXT,               -- parent span id, NULL = root
  type          TEXT NOT NULL,      -- 'span' | 'generation' | 'tool' | 'event'
  name          TEXT,
  start_time    INTEGER NOT NULL,   -- unix nanos
  end_time      INTEGER,
  status        TEXT,               -- 'ok' | 'error'
  status_msg    TEXT,
  model         TEXT,
  model_params  TEXT,               -- JSON
  input         TEXT,               -- JSON/text
  output        TEXT,               -- JSON/text
  input_tokens  INTEGER,
  output_tokens INTEGER,
  cost          REAL,
  metadata      TEXT                -- JSON: passthrough of unmapped attrs
);

CREATE INDEX idx_obs_trace   ON observations(trace_id);
CREATE INDEX idx_obs_parent  ON observations(parent_id);
CREATE INDEX idx_traces_time ON traces(start_time);
CREATE INDEX idx_traces_sess ON traces(session_id);
CREATE INDEX idx_traces_user ON traces(user_id);
CREATE INDEX idx_obs_model   ON observations(model);
```
Tiny versioned migration runner (`.sql` files via `embed.FS`).

## Ingestion + Attribute Mapping
`POST /v1/traces` — accept OTLP/HTTP protobuf (also accept JSON content-type for easy curl testing).
Parse `ResourceSpans -> ScopeSpans -> Span`; each span -> one observation:

- `trace_id`, `id` (span id), `parent_id`, times, status.
- **type:** `generation` if `gen_ai.request.model` present; else `tool` if `gen_ai.tool.name`; else `span`.
- **model:** `gen_ai.request.model`
- **tokens:** `gen_ai.usage.input_tokens`, `gen_ai.usage.output_tokens`
- **input/output:** `gen_ai.prompt.*` / `gen_ai.completion.*` (OpenLLMetry style) -> JSON.
- **model_params:** `gen_ai.request.temperature/top_p/max_tokens/...` -> JSON.
- **metadata:** dump unmapped attributes here so nothing is lost.

Trace row (upsert from root span = span with no parent):
- `user_id`: `langfuse.user.id` || `user.id`
- `session_id`: `langfuse.session.id` || `session.id`
- `name`: root span name; tags/metadata from trace-level attrs.

**Cost:** optional `pricing.json` (`model -> {input_per_1k, output_per_1k}`). Compute when model known;
prefer a `gen_ai.usage.cost` attribute if present; else NULL. Never hard-fail on unknown models.

Support **one** content convention well (OpenLLMetry `gen_ai.prompt/completion`); degrade gracefully on others.

## MVC Structure
- **Models** (`/internal/models`): `Trace`, `Observation` structs + ALL SQLite queries — the only place
  SQL lives. Queries needed: list traces (filters + cursor), get trace + observation tree, dashboard
  aggregates (per model, per day, latency p50/p95).
- **Views** (`/web/templates`): `layout.html`, `traces.html` (+ `_rows.html` partial), `trace.html`,
  `dashboard.html`.
- **Controllers** (`/internal/handlers`): one handler per page; call models, render template. HTMX:
  if `HX-Request` header is set, render the partial (e.g. just `_rows.html`) instead of the full layout.

## Routes (HTML only — no API)
- `GET /` — trace list. Query params: `from,to,model,user,session,status,cursor`. Full page, or
  `_rows` partial when `HX-Request` present (filter form + pagination swap the tbody).
- `GET /traces/{id}` — detail: header rollups (user/session, total tokens/cost/latency) + nested
  observation tree via `<details>` + expandable input/output panels (pretty-printed JSON).
- `GET /dashboard` — top-line totals + per-model and per-day tables; optional charts (see below).
- `POST /v1/traces` — OTLP ingest.
- `GET /static/*` — embedded assets.

## Charts Without an API
Dashboard handler computes aggregates, JSON-marshals them, and drops them into the template as
`<script id="chartdata" type="application/json">...</script>`. uPlot reads that DOM node on load.
No fetch, no endpoint. (Tables are the floor; charts are a nice-to-have.)

## Ops
Flags/env: `--db`, `--addr`, `--pricing`, `--retention-days`. Background retention job prunes traces
(and their observations) older than N days. Everything embedded → single binary.

## Suggested Layout
```
/main.go            wire db + ingest + handlers + templates; serve
/internal/db        open (WAL) + migrations
/internal/models    structs + queries (M)
/internal/ingest    OTLP parse + attribute mapping -> models
/internal/handlers  page handlers (C)
/web/templates      *.html (V)
/web/static         htmx.min.js, uplot, app.css
/migrations         0001_init.sql, ...
```

## Build Order
1. `db`: schema + migrations + WAL open.
2. `models`: structs + queries (list/filter, get-with-tree, aggregates).
3. `ingest`: `POST /v1/traces` parse + mapping -> models. Verify with an OTel exporter / curl.
4. handlers + templates: trace list + filters (HTMX partial swap).
5. handlers + templates: trace detail tree + I/O panels.
6. dashboard: tables + embedded-JSON charts.
7. cost/pricing + retention + config polish.

## Explicit Non-Goals (do NOT build)
- **No JSON/REST API.** Templates only; handlers talk straight to models.
- **No embeddable library, no OTel exporter package, no second entry path.**
- No prompt management/versioning, evals, datasets, experiments, scoring, annotations, playground.
- No multi-tenancy, RBAC, SSO, orgs/projects (single workspace).
- No ClickHouse / Postgres / Redis / queues / async workers.
- No client SDKs or framework-specific integrations (OTLP ingestion only).
- No agent-graph visualization.
