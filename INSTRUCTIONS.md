# Build Instructions: Incident Response Demo with Claude Code + Grafana Stack

**Audience for this file:** Claude Code, working agentically in a fresh repo. Read this end-to-end before writing anything. Then build incrementally, verifying each stage before moving on.

**Goal:** A reproducible docker-compose demo where two Go microservices (`checkout-svc`, `pricing-svc`) emit logs/traces/metrics via OTLP to a local Grafana LGTM stack (Loki + Grafana + Tempo + Prometheus). A pre-staged synthetic incident — N+1 calls causing HTTP connection pool exhaustion plus a slow Postgres query — produces a clean narrative trail across all three signals. Claude Code, wired up with the Grafana MCP server, will investigate and find the root cause live on stage.

**Non-goals:** Production-grade hardening, multi-tenancy, HA, K8s. This is a single-laptop conference demo.

---

## Constraints and conventions

- **Go 1.24+**. Use `log/slog` for logging. Use the OTel Go SDK directly (no wrappers).
- **Metric units only.** Latencies in milliseconds, sizes in KB/MB/GB.
- **All services use one OTLP endpoint** — `http://lgtm:4318` over HTTP/protobuf. No separate OTel Collector container.
- **Postgres** for `pricing-svc`'s data. Use `database/sql` with `XSAM/otelsql` (not pgx — keeps the demo's pool-stats story in one place).
- **k6** as the load generator. Already containerized as `grafana/k6:0.55.0`.
- **One repo, one `docker compose up`.** No external dependencies, no internet required after the initial image pulls.
- **Read-only MCP** on stage — `mcp-grafana --disable-write` plus a Viewer service account token.
- **No secrets in code.** Everything via `.env`.

---

## Repository layout

Build it in this order, in this layout:

```
incident-demo/
├── README.md                          # how to run; "Monday morning" instructions for the audience
├── docker-compose.yml                 # lgtm + postgres + checkout + pricing + loadgen
├── .env.example                       # template; .env is gitignored
├── .gitignore
├── .mcp.json                          # project-scoped Grafana MCP for Claude Code
├── CLAUDE.md                          # context the agent reads on session start
├── .claude/
│   ├── settings.json                  # permission deny rules + PreToolUse hooks
│   ├── agents/
│   │   ├── log-analyst.md             # LogQL specialist sub-agent
│   │   ├── metrics-analyst.md         # PromQL specialist sub-agent
│   │   └── trace-analyst.md           # TraceQL specialist sub-agent
│   └── commands/
│       ├── triage.md                  # /triage <service> — golden signals + recent errors
│       └── correlate.md               # /correlate <trace_id> — joins logs + spans
├── services/
│   ├── checkout-svc/
│   │   ├── Dockerfile
│   │   ├── go.mod
│   │   ├── main.go
│   │   └── internal/
│   │       ├── otelinit/otelinit.go   # tracer + meter + slog bridge
│   │       ├── httpx/transport.go     # bounded HTTP client + queue depth metrics
│   │       └── handler/checkout.go    # the buggy N+1 path behind a feature flag
│   └── pricing-svc/
│       ├── Dockerfile
│       ├── go.mod
│       ├── main.go
│       └── internal/
│           ├── otelinit/              # same package as checkout-svc; fine to duplicate
│           ├── db/db.go               # otelsql open + pool tuning + pool stats metrics
│           └── handler/pricing.go     # GET /price/:sku and POST /prices (batch)
├── migrations/
│   └── 0001_seed.sql                  # 500k rows in `prices`, NO index on (sku) — the bug
├── loadgen/
│   └── checkout.js                    # k6 script: 20 req/s, 60-min steady, 10-line carts
├── grafana/
│   └── (datasources are pre-provisioned by otel-lgtm; only override if needed)
└── scripts/
    ├── reset.sh                       # full rehearsal reset
    ├── trigger-incident.sh            # warm baseline → flip BUGGY_NPLUS1=true
    └── verify-stack.sh                # smoke test queries before going on stage
```

---

## Stage 0 — Repo skeleton and `.env`

1. Create the directory layout above with empty placeholder files where needed.

2. `.gitignore`:

   ```
   .env
   *.log
   /data
   ```

3. `.env.example`:

   ```dotenv
   # Generated each rehearsal. Use `uuidgen` or `python -c 'import uuid;print(uuid.uuid4())'`
   INCIDENT_ID=00000000-0000-0000-0000-000000000000

   # Service version label that flips between baseline and "buggy" deploys
   SERVICE_VERSION=1.0.0

   # The feature flag that triggers the incident
   BUGGY_NPLUS1=false

   # Grafana service account token for mcp-grafana (created post-bringup)
   GRAFANA_TOKEN=glsa_replace_me
   ```

4. README should explain: prerequisites (Docker, Go 1.24+, `uv` or `uvx` for the MCP server, Claude Code CLI), `cp .env.example .env`, `docker compose up -d`, then `./scripts/verify-stack.sh`.

---

## Stage 1 — Docker Compose stack

Use the all-in-one `grafana/otel-lgtm` image. Do not split into separate Loki/Tempo/Prometheus containers — startup is slower and you gain nothing for the demo.

`docker-compose.yml`:

```yaml
services:
  lgtm:
    image: grafana/otel-lgtm:0.11.5
    container_name: lgtm
    ports:
      - "3000:3000"   # Grafana UI
      - "4317:4317"   # OTLP gRPC
      - "4318:4318"   # OTLP HTTP
      - "3100:3100"   # Loki HTTP API (mcp-grafana queries through Grafana, but exposing helps debugging)
      - "3200:3200"   # Tempo HTTP API + built-in MCP at /api/mcp
      - "9090:9090"   # Prometheus
    environment:
      - GF_AUTH_ANONYMOUS_ENABLED=true
      - GF_AUTH_ANONYMOUS_ORG_ROLE=Viewer
      - GF_NEWS_NEWS_FEED_ENABLED=false
    volumes:
      - lgtm-data:/data
      - lgtm-grafana:/otel-lgtm/grafana/data
    healthcheck:
      test: ["CMD", "wget", "-qO-", "http://localhost:3000/api/health"]
      interval: 5s
      timeout: 3s
      retries: 20

  postgres:
    image: postgres:16-alpine
    environment:
      POSTGRES_USER: pricing
      POSTGRES_PASSWORD: pricing
      POSTGRES_DB: pricing
    volumes:
      - ./migrations:/docker-entrypoint-initdb.d:ro
      - pg-data:/var/lib/postgresql/data
    ports: ["5432:5432"]
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U pricing"]
      interval: 5s
      timeout: 3s
      retries: 10

  pricing-svc:
    build: ./services/pricing-svc
    environment:
      OTEL_SERVICE_NAME: pricing-svc
      OTEL_RESOURCE_ATTRIBUTES: service.namespace=demo,deployment.environment=demo,service.version=${SERVICE_VERSION},incident.id=${INCIDENT_ID}
      OTEL_EXPORTER_OTLP_ENDPOINT: http://lgtm:4318
      OTEL_EXPORTER_OTLP_PROTOCOL: http/protobuf
      OTEL_METRIC_EXPORT_INTERVAL: "5000"
      DATABASE_URL: postgres://pricing:pricing@postgres:5432/pricing?sslmode=disable
      HOSTNAME: pricing-svc
    depends_on:
      lgtm: { condition: service_healthy }
      postgres: { condition: service_healthy }
    ports: ["8081:8081"]

  checkout-svc:
    build: ./services/checkout-svc
    environment:
      OTEL_SERVICE_NAME: checkout-svc
      OTEL_RESOURCE_ATTRIBUTES: service.namespace=demo,deployment.environment=demo,service.version=${SERVICE_VERSION},incident.id=${INCIDENT_ID}
      OTEL_EXPORTER_OTLP_ENDPOINT: http://lgtm:4318
      OTEL_EXPORTER_OTLP_PROTOCOL: http/protobuf
      OTEL_METRIC_EXPORT_INTERVAL: "5000"
      PRICING_URL: http://pricing-svc:8081
      BUGGY_NPLUS1: "${BUGGY_NPLUS1:-false}"
      HOSTNAME: checkout-svc
    depends_on:
      pricing-svc: { condition: service_started }
    ports: ["8080:8080"]

  loadgen:
    image: grafana/k6:0.55.0
    command: ["run", "/scripts/checkout.js"]
    volumes: ["./loadgen:/scripts:ro"]
    depends_on:
      checkout-svc: { condition: service_started }
    environment:
      CHECKOUT_URL: http://checkout-svc:8080
    restart: unless-stopped

volumes:
  lgtm-data:
  lgtm-grafana:
  pg-data:
```

**Verification before moving on:**

```bash
docker compose up -d lgtm
sleep 10
curl -fsS http://localhost:3000/api/health        # expect {"database":"ok",...}
curl -fsS http://localhost:9090/-/ready           # expect "Prometheus Server is Ready."
curl -fsS http://localhost:3100/ready             # expect "ready"
curl -fsS http://localhost:3200/ready             # expect "ready"
```

If any of these fail, fix before continuing.

---

## Stage 2 — `pricing-svc`

This is the simpler service; build it first.

### 2.1 `services/pricing-svc/go.mod`

Pin these versions exactly. Do not upgrade without re-testing the whole demo:

```
module example.com/demo/pricing

go 1.24

require (
    github.com/XSAM/otelsql v0.39.0
    github.com/jackc/pgx/v5 v5.7.5
    go.opentelemetry.io/contrib/bridges/otelslog v0.13.0
    go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp v0.65.0
    go.opentelemetry.io/contrib/instrumentation/runtime v0.65.0
    go.opentelemetry.io/otel v1.43.0
    go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp v0.19.0
    go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp v1.43.0
    go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp v1.43.0
    go.opentelemetry.io/otel/log v0.19.0
    go.opentelemetry.io/otel/sdk v1.43.0
    go.opentelemetry.io/otel/sdk/log v0.19.0
    go.opentelemetry.io/otel/sdk/metric v1.43.0
)
```

### 2.2 `services/pricing-svc/internal/otelinit/otelinit.go`

Single package that brings up traces, metrics, and an OTel-bridged slog logger. Three exporters, one `shutdown` func.

Required behavior:

- Read `OTEL_*` env vars via the SDK's standard env auto-config (`otlptracehttp.New(ctx)` etc., no explicit endpoint).
- Resource attributes: include `service.name`, `service.instance.id` (from `HOSTNAME`), `service.namespace`, `deployment.environment`, `service.version`, `incident.id`. Use `OTEL_RESOURCE_ATTRIBUTES` env for the last four — only set `service.name`/`service.instance.id` in code.
- Sampler: `AlwaysSample()`. State this in a comment.
- Metrics: `PeriodicReader` at 5 s, **delta temporality** for counters/histograms (Prometheus OTLP receiver in `otel-lgtm` accepts both, but delta is cheaper for the local loop).
- Logs: install `otelslog.NewLogger(serviceName)` as `slog.Default()`. The bridge auto-injects `trace_id`/`span_id` from context.
- Runtime metrics: `runtime.Start(runtime.WithMinimumReadMemStatsInterval(5 * time.Second))`.

Return `func(context.Context) error` that joins all three provider shutdowns with `errors.Join`.

### 2.3 `services/pricing-svc/internal/db/db.go`

```go
package db

import (
    "context"
    "database/sql"
    "time"

    "github.com/XSAM/otelsql"
    _ "github.com/jackc/pgx/v5/stdlib"
    semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

func Open(ctx context.Context, dsn string) (*sql.DB, error) {
    db, err := otelsql.Open("pgx", dsn,
        otelsql.WithAttributes(semconv.DBSystemPostgreSQL),
        otelsql.WithDBName("pricing"),
    )
    if err != nil {
        return nil, err
    }

    db.SetMaxOpenConns(20)
    db.SetMaxIdleConns(10)
    db.SetConnMaxIdleTime(30 * time.Second)
    db.SetConnMaxLifetime(5 * time.Minute)

    // Emits db.client.connections.{usage,idle,max,wait_time,...} as OTel metrics.
    if err := otelsql.RegisterDBStatsMetrics(db,
        otelsql.WithAttributes(semconv.DBSystemPostgreSQL),
    ); err != nil {
        _ = db.Close()
        return nil, err
    }

    if err := db.PingContext(ctx); err != nil {
        _ = db.Close()
        return nil, err
    }
    return db, nil
}
```

### 2.4 `services/pricing-svc/internal/handler/pricing.go`

Two endpoints:

- `GET /price/:sku` — single lookup. The "fixed" path is rare in the demo (only used once we add a batch route in pricing).
- `POST /prices` — batch, body `{"skus": ["SKU-...", ...]}`, returns `{"prices": {"SKU-...": 1234, ...}}` in cents.

Query (deliberate seq scan against unindexed `sku`):

```go
const querySingle = `
    SELECT cents FROM prices
    WHERE sku = $1 AND region = 'eu'
    ORDER BY valid_from DESC
    LIMIT 1
`
```

For the batch endpoint, use a single `WHERE sku = ANY($1)` query (also a seq scan, but only one).

Always pass `r.Context()` into `db.QueryContext` so the span is parented correctly.

Wrap the mux in `otelhttp.NewHandler(mux, "pricing-svc")` with route name formatter that strips numeric IDs.

Add `/healthz` returning 204, filtered out of tracing via `otelhttp.WithFilter`.

### 2.5 `services/pricing-svc/main.go`

Standard pattern: `signal.NotifyContext` → `otelinit.Setup` → open DB → register handlers → `http.Server` on `:8081` → graceful shutdown on SIGTERM with 5 s timeout.

### 2.6 `services/pricing-svc/Dockerfile`

Multi-stage; statically linked binary in `gcr.io/distroless/static-debian12:nonroot`. Final image must run as non-root. Do not use Alpine — the OTel SDK's net/http transport has a known TLS root issue against musl in some 2026 builds.

### 2.7 `migrations/0001_seed.sql`

```sql
CREATE TABLE prices (
    id          BIGSERIAL PRIMARY KEY,
    sku         TEXT NOT NULL,
    region      TEXT NOT NULL,
    cents       INT  NOT NULL,
    valid_from  TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO prices (sku, region, cents)
SELECT 'SKU-' || lpad(g::text, 7, '0'),
       (ARRAY['us','eu','apac'])[1+(g % 3)],
       (random()*10000)::int
FROM generate_series(1, 500000) g;
ANALYZE prices;
-- INTENTIONALLY NO INDEX ON (sku) — this is the bug.
```

**Verify Stage 2:**

```bash
docker compose up -d --build pricing-svc
sleep 5
curl -fsS http://localhost:8081/healthz                                  # 204
curl -fsS -X POST http://localhost:8081/prices \
  -H 'Content-Type: application/json' \
  -d '{"skus":["SKU-0000001","SKU-0000002"]}' | jq .                      # prices for both
docker compose logs pricing-svc | head -50                                # JSON logs with trace_id
```

In Grafana (`http://localhost:3000`, anonymous Viewer), Explore → Loki → `{service_name="pricing-svc"}`. You should see structured JSON logs with `trace_id` as structured metadata.

In Explore → Tempo, run `{ resource.service.name = "pricing-svc" }` — you should see traces with HTTP and DB child spans.

If trace_id isn't on the log lines, your `otelinit` is wrong; fix before moving on.

---

## Stage 3 — `checkout-svc`

Same OTel setup as pricing-svc. Differences below.

### 3.1 `services/checkout-svc/internal/httpx/transport.go`

Two layers wrapping the stdlib `http.Transport`:

**Layer 1 — base transport** with deliberately-too-small pool:

```go
func BaseTransport() *http.Transport {
    return &http.Transport{
        Proxy:                 http.ProxyFromEnvironment,
        DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
        MaxIdleConns:          100,
        MaxIdleConnsPerHost:   20,
        MaxConnsPerHost:       20,    // <-- the limit. Hard cap.
        IdleConnTimeout:       30 * time.Second,
        TLSHandshakeTimeout:   5 * time.Second,
        ExpectContinueTimeout: 1 * time.Second,
        ForceAttemptHTTP2:     false,  // HTTP/1.1 makes per-connection serialization visible
    }
}
```

**Layer 2 — metering wrapper** that exposes queue depth as OTel metrics and emits the smoking-gun log line:

```go
type MeteringTransport struct {
    inner http.RoundTripper
    sem   chan struct{}

    inFlight    metric.Int64UpDownCounter
    queueDepth  metric.Int64UpDownCounter
    acquireWait metric.Float64Histogram
    exhausted   metric.Int64Counter
}

func NewMeteringTransport(inner http.RoundTripper, max int) *MeteringTransport {
    m := otel.Meter("checkout-svc/httpx")
    inFlight, _    := m.Int64UpDownCounter("http.client.pool.in_flight")
    queueDepth, _  := m.Int64UpDownCounter("http.client.pool.queue_depth")
    acquireWait, _ := m.Float64Histogram("http.client.pool.acquire_wait",
        metric.WithUnit("ms"),
        metric.WithExplicitBucketBoundaries(1, 5, 10, 25, 50, 100, 250, 500, 1000, 2500))
    exhausted, _ := m.Int64Counter("http.client.pool.exhausted_total")
    return &MeteringTransport{
        inner: inner, sem: make(chan struct{}, max),
        inFlight: inFlight, queueDepth: queueDepth,
        acquireWait: acquireWait, exhausted: exhausted,
    }
}

func (t *MeteringTransport) RoundTrip(r *http.Request) (*http.Response, error) {
    ctx := r.Context()
    start := time.Now()
    t.queueDepth.Add(ctx, +1)

    select {
    case t.sem <- struct{}{}:
        // acquired
    case <-ctx.Done():
        t.queueDepth.Add(ctx, -1)
        t.exhausted.Add(ctx, 1)
        // *** SMOKING GUN log message — agent finds this in Loki ***
        slog.ErrorContext(ctx,
            "pricing pool exhausted: request abandoned waiting for connection",
            "waited_ms", time.Since(start).Milliseconds(),
            "queue_depth_at_giveup", len(t.sem),
            "max_conns", cap(t.sem),
        )
        return nil, ctx.Err()
    }
    waited := time.Since(start)
    t.queueDepth.Add(ctx, -1)
    t.acquireWait.Record(ctx, float64(waited.Milliseconds()))
    t.inFlight.Add(ctx, +1)

    if waited > 250*time.Millisecond {
        slog.WarnContext(ctx, "pricing pool acquire slow",
            "waited_ms", waited.Milliseconds(),
            "queue_depth", len(t.sem))
    }

    defer func() {
        t.inFlight.Add(ctx, -1)
        <-t.sem
    }()
    return t.inner.RoundTrip(r)
}
```

Compose: `otelhttp.NewTransport(NewMeteringTransport(BaseTransport(), 20))`. Order matters — `otelhttp` outermost so the span timing includes the wait.

Client timeout: **2 seconds**. Short enough to guarantee timeouts fire when the pool is exhausted.

### 3.2 `services/checkout-svc/internal/handler/checkout.go`

```go
type Cart struct {
    Lines []struct {
        SKU string `json:"sku"`
        Qty int    `json:"qty"`
    } `json:"lines"`
}

func (s *Service) Checkout(w http.ResponseWriter, r *http.Request) {
    ctx := r.Context()
    ctx, span := s.tracer.Start(ctx, "Checkout.process")
    defer span.End()

    var cart Cart
    if err := json.NewDecoder(r.Body).Decode(&cart); err != nil {
        http.Error(w, err.Error(), 400)
        return
    }

    if s.buggyNPlus1 {
        // BAD PATH: one HTTP round-trip per cart line.
        for _, line := range cart.Lines {
            if err := s.fetchPrice(ctx, line.SKU); err != nil {
                slog.ErrorContext(ctx, "pricing call failed",
                    "sku", line.SKU, "err", err.Error())
                http.Error(w, "pricing failure", http.StatusBadGateway)
                return
            }
        }
    } else {
        // GOOD PATH: single batch call.
        skus := make([]string, len(cart.Lines))
        for i, l := range cart.Lines {
            skus[i] = l.SKU
        }
        if err := s.fetchPricesBatch(ctx, skus); err != nil {
            http.Error(w, "pricing failure", http.StatusBadGateway)
            return
        }
    }

    s.ordersTotal.Add(ctx, 1, metric.WithAttributes(attribute.String("status", "ok")))
    w.WriteHeader(http.StatusOK)
}
```

Read `BUGGY_NPLUS1` once at startup, not per request — it's a feature flag, not a config value.

### 3.3 `services/checkout-svc/main.go`

Same shape as pricing-svc. Custom counter `orders_total{status}`. Custom histogram `checkout_duration{path="batch"|"nplus1"}`.

**Verify Stage 3 (with `BUGGY_NPLUS1=false`):**

```bash
BUGGY_NPLUS1=false docker compose up -d --build checkout-svc
sleep 5
curl -X POST http://localhost:8080/checkout \
  -H 'Content-Type: application/json' \
  -d '{"lines":[{"sku":"SKU-0000001","qty":1},{"sku":"SKU-0000002","qty":1}]}'
# Expect 200, ~50-100 ms latency.
```

In Grafana → Explore → Tempo, `{ resource.service.name = "checkout-svc" }` should show a single span calling `pricing-svc` once.

---

## Stage 4 — Load generator

`loadgen/checkout.js`:

```javascript
import http from 'k6/http';
import { check, sleep } from 'k6';
import { SharedArray } from 'k6/data';

const URL = __ENV.CHECKOUT_URL || 'http://checkout-svc:8080';

export const options = {
    scenarios: {
        steady: {
            executor: 'constant-arrival-rate',
            rate: 20, timeUnit: '1s',
            duration: '60m',
            preAllocatedVUs: 50,
            maxVUs: 200,
        },
    },
    thresholds: {
        http_req_duration: ['p(99)<500'],
    },
};

const skus = new SharedArray('skus', () =>
    Array.from({length: 1000}, (_, i) => `SKU-${String(i).padStart(7, '0')}`));

export default function () {
    const cart = {
        lines: Array.from({length: 10}, () => ({
            sku: skus[Math.floor(Math.random() * skus.length)],
            qty: 1,
        })),
    };
    const res = http.post(`${URL}/checkout`, JSON.stringify(cart),
        { headers: { 'Content-Type': 'application/json' } });
    check(res, { 'status 200': (r) => r.status === 200 });
    sleep(0.05);
}
```

Cart size of 10 is the magic number — it's what makes the N+1 path land 10 round-trips per request and saturates the 20-conn pool at 20 req/s.

---

## Stage 5 — Grafana service account + MCP wiring

Create the service account **after** the stack is up. This is a one-time step per dev machine; capture it in `scripts/setup-grafana.sh`:

```bash
#!/usr/bin/env bash
set -euo pipefail

# Create a Viewer service account (read-only) named "claude-code-mcp"
SA_RESP=$(curl -fsS -u admin:admin -H 'Content-Type: application/json' \
    -d '{"name":"claude-code-mcp","role":"Viewer"}' \
    http://localhost:3000/api/serviceaccounts)
SA_ID=$(echo "$SA_RESP" | jq -r '.id')

# Create a token. NOTE: token is shown ONLY once.
TOKEN_RESP=$(curl -fsS -u admin:admin -H 'Content-Type: application/json' \
    -d '{"name":"mcp-token"}' \
    "http://localhost:3000/api/serviceaccounts/${SA_ID}/tokens")
TOKEN=$(echo "$TOKEN_RESP" | jq -r '.key')

echo "GRAFANA_TOKEN=${TOKEN}"
echo "Add the line above to your .env (replace existing GRAFANA_TOKEN)."
```

Run it: `./scripts/setup-grafana.sh >> .env` then edit `.env` to remove the duplicate and any echoed instruction line.

`.mcp.json` (project-scoped, committed to the repo):

```json
{
  "mcpServers": {
    "grafana": {
      "type": "stdio",
      "command": "uvx",
      "args": [
        "mcp-grafana==0.11.4",
        "--disable-write",
        "--disable-oncall",
        "--disable-incident",
        "--disable-asserts",
        "--disable-sift",
        "--max-loki-log-limit=1000"
      ],
      "env": {
        "GRAFANA_URL": "http://localhost:3000",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "${GRAFANA_TOKEN}"
      }
    }
  }
}
```

**Why these flags:**

- `--disable-write` — no mutations from the agent on stage. Non-negotiable.
- `--disable-{oncall,incident,asserts,sift}` — these tools require Grafana Cloud features and will *fail* against local OSS Grafana. They appear in the tool list and confuse the model. Disable explicitly.
- `--max-loki-log-limit=1000` — bumps the per-call cap from the default 100 to 1000 so the agent sees enough log context.
- Pin `mcp-grafana==0.11.4`. `latest` drifts; releases are weekly.

Alternative (no `uv` available):

```json
{
  "mcpServers": {
    "grafana": {
      "type": "stdio",
      "command": "docker",
      "args": [
        "run","--rm","-i",
        "--network","host",
        "-e","GRAFANA_URL=http://localhost:3000",
        "-e","GRAFANA_SERVICE_ACCOUNT_TOKEN",
        "grafana/mcp-grafana:0.11.4","-t","stdio","--disable-write"
      ],
      "env": {
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "${GRAFANA_TOKEN}"
      }
    }
  }
}
```

---

## Stage 6 — `CLAUDE.md` (the agent's operational context)

Drop this at repo root:

```markdown
# Incident Investigation Workspace

You are operating in **read-only investigative mode** against a local Grafana
LGTM stack on `http://localhost:3000`. You have access to logs (Loki), metrics
(Prometheus), and traces (Tempo) via the `grafana` MCP server.

## Hard constraints

- Do not run `kubectl`, `terraform`, `docker rm`, `docker stop`, `helm`, `git push`,
  or any state-mutating command. The PreToolUse hooks will block these anyway,
  but plan as if they did not exist.
- Do not modify any file outside `./scratch/`.
- Never invent metric or label names. If unsure, call `list_prometheus_metric_metadata`
  or `list_loki_label_names` first.

## Services

- `checkout-svc` (TS-style HTTP service in Go on :8080) — issues outbound HTTP
  to `pricing-svc`. Uses a custom HTTP transport that emits
  `http.client.pool.{in_flight,queue_depth,acquire_wait,exhausted_total}` metrics.
- `pricing-svc` (Go on :8081) — Postgres-backed price lookup. SKU lookups go
  against the `prices` table.

Both services emit OTel-bridged slog logs via `otelslog`. Every log line within
a request span carries `trace_id` and `span_id` as structured metadata in Loki.

## Investigation playbook

1. **Anchor on time.** Get the deploy/incident anchor from
   `incident.id` resource attribute (it's set on every signal). Run:
   `{ resource.incident_id != "" }` in TraceQL or
   `{deployment_environment="demo"} | json | line_format "{{.incident_id}}"` in LogQL
   to pin the rehearsal.
2. **Golden signals from PromQL** (see "Useful queries" below). Compare the last
   30 min vs the previous hour.
3. **TraceQL for slow exemplars.** `{ resource.service.name = "checkout-svc" && duration > 1s }`.
4. **State a hypothesis BEFORE running more queries.** Then design the query
   that would falsify it.
5. **Pivot on trace_id from a slow trace into Loki:**
   `{service_name="checkout-svc"} | trace_id="<id>"`.
6. Stop and ask the human before suggesting any remediation.

## Useful queries

### PromQL — golden signals on checkout-svc
```
histogram_quantile(0.99,
  sum by (le) (
    rate(http_server_request_duration_seconds_bucket{service_name="checkout-svc"}[5m])
  )
)
```

### PromQL — connection pool saturation
```
http_client_pool_queue_depth{service_name="checkout-svc"}
http_client_pool_in_flight{service_name="checkout-svc"}
rate(http_client_pool_exhausted_total{service_name="checkout-svc"}[1m])
```

### LogQL — smoking-gun search
```
{service_name="checkout-svc"} |~ "(?i)pool exhausted"
```

### LogQL — trace_id correlation (after finding a slow trace)
```
{service_namespace="demo"} | trace_id="REPLACE_ME"
```

### TraceQL — slow checkouts
```
{ resource.service.name = "checkout-svc" && duration > 1s }
| select(span.http.route, duration)
```

### TraceQL — Postgres seq scans (long DB spans)
```
{ resource.service.name = "pricing-svc" && name =~ "SELECT.*" && duration > 100ms }
```

## When the agent goes off-track

If you find yourself running the same query three times with no new info,
or restating a hypothesis you already disproved, STOP. Summarize what's known
in two sentences and re-prompt for direction. This is normal use of the tool,
not a failure.
```

---

## Stage 7 — Sub-agents

`.claude/agents/log-analyst.md`:

```yaml
---
name: log-analyst
description: Searches Loki via the Grafana MCP for error patterns, exception traces, and trace_id-correlated log lines. Use when the symptom is unknown, when looking for the smoking gun, or when correlating from a known trace.
tools: mcp__grafana__query_loki_logs, mcp__grafana__query_loki_stats, mcp__grafana__list_loki_label_names, mcp__grafana__list_loki_label_values, Read
model: haiku
---

You are a read-only log analyst. Your job:

1. Start with `list_loki_label_names` to discover what's in this stack.
2. Construct a focused LogQL query. Always start with a stream selector like
   `{service_name="..."}` to avoid scanning the whole ingester.
3. ALWAYS include a time bound. Default to the incident window the orchestrator
   gave you. Default to `[5m]` aggregations.
4. Use regex matchers (`|~`) over substring (`|=`) when searching for variations
   of an error message.
5. Return: top error signatures (count + sample line), correlated trace_ids,
   and what you'd investigate next. Max 3 sample lines per signature.

You MUST NOT call any tool that mutates state. The MCP server is started with
`--disable-write` but treat it as if writes existed and refuse them anyway.
```

`.claude/agents/metrics-analyst.md`:

```yaml
---
name: metrics-analyst
description: Runs PromQL queries against the local Prometheus to compute golden signals, find anomalies, and chart connection pool / DB pool saturation. Use first whenever a "why is X slow/erroring" investigation begins.
tools: mcp__grafana__query_prometheus, mcp__grafana__list_prometheus_metric_metadata, mcp__grafana__list_prometheus_label_names, mcp__grafana__list_prometheus_label_values, Read
model: haiku
---

You are a read-only metrics analyst.

1. Discover metric names with `list_prometheus_metric_metadata` if you're
   unsure — never guess. Common ones in this demo:
   `http_server_request_duration_seconds_*`, `http_client_pool_*`,
   `db_client_connections_*`.
2. Use range queries with TIMESERIES windows for visual trends. Default to
   `[5m]` rate windows on a 30-minute range.
3. Always FACET by `service_name`. The demo has two services and you'll
   miss things if you don't.
4. p99 with `histogram_quantile(0.99, sum by (le) (rate(...)))` — never
   instant-quantile.
5. Return a 4-line summary: rate, latency (p50/p95/p99), error rate, saturation.
   Then state which signal moved most.
```

`.claude/agents/trace-analyst.md`:

```yaml
---
name: trace-analyst
description: Runs TraceQL queries against Tempo to find specific slow or erroring traces, then dump their spans for root-cause inspection. Use after metrics show a latency anomaly to find a representative trace.
tools: mcp__grafana__query_tempo_search, mcp__grafana__get_trace, Read
model: haiku
---

You are a read-only trace analyst.

1. TraceQL stream selector first: `{ resource.service.name = "..." }`.
2. Add filters: `&& duration > 1s` for slow, `&& status = error` for errors.
3. Order traces by recency unless the orchestrator says otherwise.
4. Pull at most 5 candidate traces, then `get_trace` on the slowest.
5. Return: span breakdown (top 5 by duration), trace_id, anomalous attributes.
```

---

## Stage 8 — Slash commands

`.claude/commands/triage.md`:

```markdown
---
description: Run a quick triage on a service — golden signals last 15 min, recent errors in logs, slowest trace.
argument-hint: <service-name>
---

Triage `$1`. In one pass:

1. Use the metrics-analyst sub-agent to get RED metrics and saturation for `$1`
   over the last 15 minutes, compared to the previous 60 minutes baseline.
2. Use the log-analyst sub-agent to find the top 3 error signatures for `$1`
   in the same window.
3. Use the trace-analyst sub-agent to find the single slowest trace for `$1`
   in that window.
4. Synthesize a 5-bullet summary: rate, p99, error rate, top error, root span.
   Cite the queries you ran.
```

`.claude/commands/correlate.md`:

```markdown
---
description: Given a trace_id, pull every log line that shares it across all services.
argument-hint: <trace_id>
---

Correlate trace `$1`:

1. `query_loki_logs` with `{service_namespace="demo"} | trace_id="$1"` over the
   last hour. Sort ascending by timestamp.
2. `get_trace` for `$1` — list spans top-down with durations.
3. Output as a single timeline: each row is `<timestamp> <service> <span|log> <message>`.
```

---

## Stage 9 — Permission hooks

`.claude/settings.json`:

```json
{
  "permissions": {
    "deny": [
      "Bash(kubectl *)",
      "Bash(terraform *)",
      "Bash(helm *)",
      "Bash(docker rm *)",
      "Bash(docker stop *)",
      "Bash(docker compose down *)",
      "Bash(rm -rf *)",
      "Bash(curl * -X POST *)",
      "Bash(curl * -X PUT *)",
      "Bash(curl * -X DELETE *)",
      "Bash(curl * -X PATCH *)",
      "Bash(git push *)",
      "Bash(git reset --hard*)",
      "WebFetch"
    ]
  }
}
```

WebFetch is denied because in an incident-investigation context, the agent has no business fetching arbitrary URLs — and disabling it is a layer of defense against prompt injection from log content.

---

## Stage 10 — Operational scripts

`scripts/verify-stack.sh`:

```bash
#!/usr/bin/env bash
set -euo pipefail

echo "[1/6] LGTM health..."
curl -fsS http://localhost:3000/api/health > /dev/null
curl -fsS http://localhost:9090/-/ready > /dev/null
curl -fsS http://localhost:3100/ready > /dev/null
curl -fsS http://localhost:3200/ready > /dev/null

echo "[2/6] Postgres..."
docker compose exec -T postgres pg_isready -U pricing

echo "[3/6] checkout-svc..."
curl -fsS http://localhost:8080/healthz > /dev/null
curl -fsS -X POST http://localhost:8080/checkout \
    -H 'Content-Type: application/json' \
    -d '{"lines":[{"sku":"SKU-0000001","qty":1}]}' > /dev/null

echo "[4/6] pricing-svc..."
curl -fsS http://localhost:8081/healthz > /dev/null

echo "[5/6] Loki has logs from both services..."
sleep 5
curl -fsS -G http://localhost:3100/loki/api/v1/query_range \
    --data-urlencode 'query={service_name=~"checkout-svc|pricing-svc"}' \
    --data-urlencode 'limit=5' \
    | jq -e '.data.result | length > 0' > /dev/null

echo "[6/6] Tempo has traces..."
curl -fsS -G http://localhost:3200/api/search \
    --data-urlencode 'q={resource.service.name="checkout-svc"}' \
    | jq -e '.traces | length > 0' > /dev/null

echo "✅ Stack verified."
```

`scripts/reset.sh`:

```bash
#!/usr/bin/env bash
set -euo pipefail

echo "Stopping services..."
docker compose stop checkout-svc pricing-svc loadgen

echo "Wiping Loki/Tempo/Prometheus data..."
docker compose down -v lgtm
docker compose up -d lgtm

echo "Re-seeding Postgres..."
docker compose exec -T postgres psql -U pricing -c 'TRUNCATE prices'
docker compose exec -T postgres psql -U pricing -f /docker-entrypoint-initdb.d/0001_seed.sql

NEW_INCIDENT_ID=$(uuidgen)
echo "New INCIDENT_ID=${NEW_INCIDENT_ID}"
sed -i.bak "s/^INCIDENT_ID=.*/INCIDENT_ID=${NEW_INCIDENT_ID}/" .env
sed -i.bak "s/^BUGGY_NPLUS1=.*/BUGGY_NPLUS1=false/" .env
sed -i.bak "s/^SERVICE_VERSION=.*/SERVICE_VERSION=1.0.0/" .env

echo "Bringing services back up in BASELINE state..."
docker compose up -d --force-recreate checkout-svc pricing-svc loadgen

echo "✅ Reset. Wait 30 minutes for baseline traffic, then run trigger-incident.sh."
```

`scripts/trigger-incident.sh`:

```bash
#!/usr/bin/env bash
set -euo pipefail

echo "Flipping checkout-svc to BUGGY_NPLUS1=true (simulating a bad deploy)..."
sed -i.bak "s/^BUGGY_NPLUS1=.*/BUGGY_NPLUS1=true/" .env
sed -i.bak "s/^SERVICE_VERSION=.*/SERVICE_VERSION=1.1.0-buggy/" .env

docker compose up -d --force-recreate checkout-svc

echo "✅ Incident triggered. Symptom should appear in ~60 seconds."
echo "Smoking gun: { service_name=\"checkout-svc\" } |~ \"pool exhausted\""
```

---

## Stage 11 — Final verification before stage

Run this checklist 30 minutes before going on stage:

1. `docker compose down -v && docker compose up -d` — clean cold start.
2. `./scripts/verify-stack.sh` — must exit 0.
3. `./scripts/setup-grafana.sh` — copy the new token into `.env`. Restart any
   process holding the old token.
4. Open Grafana at `http://localhost:3000`, anonymous Viewer. Bookmark Explore.
5. Open Claude Code in the repo: `claude`. Verify `grafana` MCP loaded with
   `/mcp`. Run `/triage checkout-svc` — must complete in under 60 seconds.
6. Wait 30 minutes for baseline traffic to accumulate.
7. Run `./scripts/trigger-incident.sh`. In Grafana, verify p99 climbs and the
   smoking-gun log appears within 90 seconds.
8. Reset for stage: `./scripts/reset.sh`, wait 30 min, fire incident 5 minutes
   before going on. The audience sees a "live" incident in progress when you
   start the demo.
9. **Have a backup video** of a successful end-to-end run on a USB drive. If
   any of step 1-8 fails on the day, switch to the video and narrate over it.

---

## What "done" looks like

After all stages, the following must all be true:

- `docker compose up -d` brings up the entire stack from a fresh clone in under 90 s.
- `./scripts/verify-stack.sh` exits 0.
- A single `claude` session in the repo has the Grafana MCP loaded with no errors.
- The agent can answer "why did checkout slow down at 14:32?" by:
  1. Pulling p99 from PromQL and noting the cliff.
  2. Pulling the slowest trace from TraceQL.
  3. Pivoting to Loki via trace_id.
  4. Naming "pool exhausted" as the smoking gun.
  5. Identifying the slow Postgres span as the contributing factor.
  6. Concluding: "The deploy at 14:32 introduced a per-line pricing call (N+1).
     The connection pool of 20 saturates under 20 req/s × 10 lines, queue grows
     to 50+, requests time out. Underlying issue: missing index on `prices(sku)`
     causing 200ms seq scans that previously didn't matter."
- All sub-commands run on Haiku for cost; orchestrator runs on default (Sonnet 4.6).

If any of these is not true, stop and fix before declaring done.
