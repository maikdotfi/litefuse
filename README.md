# litefuse

A lightweight, single-binary LLM observability server — a minimal Langfuse-style
clone. OTLP/HTTP in, SQLite out, server-rendered HTML for browsing. No JSON API,
no client SDKs: point any OpenTelemetry exporter at it.

## Quick start

```sh
go build -o litefuse .
./litefuse --db litefuse.db --addr :4000 --pricing pricing.example.json
```

Then open <http://localhost:4000>.

### Demo data

To explore the UI without wiring up an exporter, start with `--demo`. It seeds
the database with ~60 synthetic traces (multiple models, users, sessions, tool
calls, nested observation trees, and a few errors) spread over the last 10 days,
then serves normally:

```sh
./litefuse --demo --db demo.db
```

The seed uses a fixed RNG seed, so re-running `--demo` refreshes the sample
timestamps in place rather than piling up duplicate rows.

Point your app's OpenTelemetry OTLP/HTTP exporter at `http://localhost:4000/v1/traces`.
Spans using the OpenLLMetry `gen_ai.*` attribute convention are mapped to
generations automatically.

## Configuration

| Flag | Env | Default | Purpose |
|------|-----|---------|---------|
| `--db` | `LITEFUSE_DB` | `litefuse.db` | SQLite database path (WAL mode) |
| `--addr` | `LITEFUSE_ADDR` | `:4000` | HTTP listen address |
| `--pricing` | `LITEFUSE_PRICING` | _(none)_ | Optional `model -> {input_per_1k, output_per_1k}` JSON for cost computation |
| `--retention-days` | `LITEFUSE_RETENTION_DAYS` | `0` | Prune traces older than N days (`0` = keep forever) |
| `--demo` | _(none)_ | `false` | Seed synthetic sample traces on startup, then serve |

## Routes

- `GET /` — trace list with filters (`from,to,model,user,session,status`) and
  HTMX-powered pagination.
- `GET /traces/{id}` — trace detail: header rollups + nested observation tree
  with expandable input/output panels.
- `GET /dashboard` — top-line totals, per-model and per-day tables, daily chart.
- `POST /v1/traces` — OTLP/HTTP ingest (protobuf, or JSON for `curl` testing).

## Attribute mapping

Each OTLP span becomes one observation. Type detection:

- **generation** when `gen_ai.request.model` is present (model, tokens, cost),
- **tool** when `gen_ai.tool.name` is present,
- **span** otherwise.

Input/output are read from OpenLLMetry indexed messages
(`gen_ai.prompt.<i>.{role,content}` / `gen_ai.completion.<i>.*`). Request params
(`gen_ai.request.temperature`, ...) become `model_params`. Unmapped attributes
are preserved as JSON `metadata` so nothing is lost. Trace identity (user,
session, name, tags) is taken from the root span.

Cost prefers an explicit `gen_ai.usage.cost` attribute, else computes from the
pricing table (case-insensitive, with longest-prefix fallback so dated model
ids match a base entry). Unknown models simply yield no cost — never an error.

## Architecture

Standard MVC, one static binary (templates + assets embedded):

```
main.go              wire db + ingest + handlers + static; serve
internal/db          WAL open + embedded versioned migrations
internal/models      structs + ALL SQLite queries (M)
internal/ingest      OTLP parse + attribute mapping + cost (-> models)
internal/handlers    page handlers + html/template render (C)
web/templates        layout, traces, trace, dashboard (V)
web/static           htmx, uPlot, app.css
```

## Tests

```sh
go test ./...
```

Covers attribute mapping, over-the-wire protobuf/JSON ingest, empty-DB
aggregates, and a full ingest→render integration pass over all three pages.
