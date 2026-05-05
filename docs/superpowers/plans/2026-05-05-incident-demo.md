# Incident Response Demo Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a reproducible Docker Compose demo where two Go microservices emit logs/traces/metrics to a Grafana LGTM stack, with a pre-staged N+1 incident that Claude Code investigates live via Grafana MCP.

**Architecture:** Two Go services (`checkout-svc` calls `pricing-svc`) instrumented with OpenTelemetry, backed by Postgres and Grafana LGTM all-in-one. A feature flag `BUGGY_NPLUS1` switches checkout from batch pricing to per-line N+1 calls, exhausting a 20-connection HTTP pool. k6 generates 20 req/s load with 10-line carts.

**Tech Stack:** Go 1.24, OpenTelemetry Go SDK, XSAM/otelsql, Postgres 16, Grafana otel-lgtm 0.11.5, k6 0.55.0, mcp-grafana 0.11.4

---

## File Structure

```
incident-demo/  (repo root: /Users/arcade/Documents/playground/claude-incidents/)
├── README.md
├── docker-compose.yml
├── .env.example
├── .gitignore
├── .mcp.json
├── CLAUDE.md
├── .claude/
│   ├── settings.json
│   ├── agents/
│   │   ├── log-analyst.md
│   │   ├── metrics-analyst.md
│   │   └── trace-analyst.md
│   └── commands/
│       ├── triage.md
│       └── correlate.md
├── services/
│   ├── checkout-svc/
│   │   ├── Dockerfile
│   │   ├── go.mod  (+ go.sum generated)
│   │   ├── main.go
│   │   └── internal/
│   │       ├── otelinit/otelinit.go
│   │       ├── httpx/transport.go
│   │       └── handler/checkout.go
│   └── pricing-svc/
│       ├── Dockerfile
│       ├── go.mod  (+ go.sum generated)
│       ├── main.go
│       └── internal/
│           ├── otelinit/otelinit.go
│           ├── db/db.go
│           └── handler/pricing.go
├── migrations/
│   └── 0001_seed.sql
├── loadgen/
│   └── checkout.js
├── grafana/        (empty — datasources pre-provisioned by otel-lgtm)
└── scripts/
    ├── setup-grafana.sh
    ├── reset.sh
    ├── trigger-incident.sh
    └── verify-stack.sh
```

---

### Task 1: Repo Skeleton + Config Files

**Files:**
- Create: `.gitignore`
- Create: `.env.example`
- Create: `README.md`
- Create: `.mcp.json`
- Create: `CLAUDE.md`
- Create: `.claude/settings.json`
- Create: `.claude/agents/log-analyst.md`
- Create: `.claude/agents/metrics-analyst.md`
- Create: `.claude/agents/trace-analyst.md`
- Create: `.claude/commands/triage.md`
- Create: `.claude/commands/correlate.md`
- Create: `migrations/0001_seed.sql`
- Create: `loadgen/checkout.js`
- Create: `scripts/setup-grafana.sh`
- Create: `scripts/reset.sh`
- Create: `scripts/trigger-incident.sh`
- Create: `scripts/verify-stack.sh`

All content for these files is specified verbatim in INSTRUCTIONS.md Stages 0, 4, 5, 6, 7, 8, 9, 10. This task creates every file that is NOT Go code or docker-compose.

- [ ] **Step 1: Create directory structure**

```bash
mkdir -p .claude/agents .claude/commands services/checkout-svc/internal/{otelinit,httpx,handler} services/pricing-svc/internal/{otelinit,db,handler} migrations loadgen grafana scripts
```

- [ ] **Step 2: Create `.gitignore`**

```
.env
*.log
/data
```

- [ ] **Step 3: Create `.env.example`**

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

- [ ] **Step 4: Create `README.md`**

Content: prerequisites (Docker, Go 1.24+, `uv`/`uvx`, Claude Code CLI), setup steps (`cp .env.example .env`, `docker compose up -d`, `./scripts/verify-stack.sh`), demo workflow (baseline → trigger → investigate).

- [ ] **Step 5: Create `.mcp.json`**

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

- [ ] **Step 6: Create `CLAUDE.md`**

Content from INSTRUCTIONS.md Stage 6 verbatim — investigation playbook, useful queries, hard constraints.

- [ ] **Step 7: Create `.claude/settings.json`**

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

- [ ] **Step 8: Create sub-agent files**

Create `.claude/agents/log-analyst.md`, `.claude/agents/metrics-analyst.md`, `.claude/agents/trace-analyst.md` — content from INSTRUCTIONS.md Stage 7 verbatim.

- [ ] **Step 9: Create slash command files**

Create `.claude/commands/triage.md`, `.claude/commands/correlate.md` — content from INSTRUCTIONS.md Stage 8 verbatim.

- [ ] **Step 10: Create `migrations/0001_seed.sql`**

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

- [ ] **Step 11: Create `loadgen/checkout.js`**

k6 script from INSTRUCTIONS.md Stage 4 verbatim.

- [ ] **Step 12: Create operational scripts**

Create `scripts/setup-grafana.sh`, `scripts/reset.sh`, `scripts/trigger-incident.sh`, `scripts/verify-stack.sh` — content from INSTRUCTIONS.md Stage 5 and 10 verbatim. Make all executable (`chmod +x`).

- [ ] **Step 13: Init git repo and commit**

```bash
git init
git add -A
git commit -m "feat: repo skeleton with config, scripts, and migration"
```

---

### Task 2: Docker Compose + LGTM Verification

**Files:**
- Create: `docker-compose.yml`

- [ ] **Step 1: Create `docker-compose.yml`**

Content from INSTRUCTIONS.md Stage 1 verbatim — all 5 services (lgtm, postgres, pricing-svc, checkout-svc, loadgen) plus 3 named volumes.

- [ ] **Step 2: Copy `.env.example` to `.env`**

```bash
cp .env.example .env
```

- [ ] **Step 3: Bring up LGTM only and verify**

```bash
docker compose up -d lgtm
sleep 15
curl -fsS http://localhost:3000/api/health
curl -fsS http://localhost:9090/-/ready
curl -fsS http://localhost:3100/ready
curl -fsS http://localhost:3200/ready
```

Expected: all return healthy responses. If any fail, fix before proceeding.

- [ ] **Step 4: Commit**

```bash
git add docker-compose.yml .env
git commit -m "feat: docker-compose with Grafana LGTM stack"
```

---

### Task 3: pricing-svc — Go Module + OTel Init

**Files:**
- Create: `services/pricing-svc/go.mod`
- Create: `services/pricing-svc/internal/otelinit/otelinit.go`

- [ ] **Step 1: Create `services/pricing-svc/go.mod`**

Module `example.com/demo/pricing`, Go 1.24, with exact dependency versions from INSTRUCTIONS.md Stage 2.1.

- [ ] **Step 2: Write `services/pricing-svc/internal/otelinit/otelinit.go`**

Package `otelinit` with `func Setup(ctx context.Context, serviceName string) (func(context.Context) error, error)`.

Behavior per INSTRUCTIONS.md Stage 2.2:
- Resource: `service.name` from param, `service.instance.id` from `HOSTNAME` env. Other attrs from `OTEL_RESOURCE_ATTRIBUTES` env (auto-detected by SDK).
- Traces: `otlptracehttp.New(ctx)` exporter → `TracerProvider` with `AlwaysSample`.
- Metrics: `otlpmetrichttp.New(ctx)` exporter with `WithTemporalitySelector` returning delta → `PeriodicReader` at 5s → `MeterProvider`.
- Logs: `otlploghttp.New(ctx)` exporter → `LoggerProvider` → `otelslog.NewHandler` → set as `slog.SetDefault`.
- Runtime: `runtime.Start(runtime.WithMinimumReadMemStatsInterval(5 * time.Second))`.
- Return shutdown func joining all three providers via `errors.Join`.

- [ ] **Step 3: Run `go mod tidy` to generate `go.sum`**

```bash
cd services/pricing-svc && go mod tidy
```

- [ ] **Step 4: Verify it compiles**

```bash
cd services/pricing-svc && go build ./internal/otelinit/
```

Expected: no errors.

- [ ] **Step 5: Commit**

```bash
git add services/pricing-svc/
git commit -m "feat(pricing-svc): go module and otelinit package"
```

---

### Task 4: pricing-svc — DB + Handler + Main + Dockerfile

**Files:**
- Create: `services/pricing-svc/internal/db/db.go`
- Create: `services/pricing-svc/internal/handler/pricing.go`
- Create: `services/pricing-svc/main.go`
- Create: `services/pricing-svc/Dockerfile`

- [ ] **Step 1: Create `services/pricing-svc/internal/db/db.go`**

Content from INSTRUCTIONS.md Stage 2.3 verbatim — `func Open(ctx, dsn) (*sql.DB, error)` with otelsql, pool tuning (20/10/30s/5m), `RegisterDBStatsMetrics`, ping.

- [ ] **Step 2: Create `services/pricing-svc/internal/handler/pricing.go`**

Package `handler`. Struct `Service` holding `*sql.DB`.

Two endpoints per INSTRUCTIONS.md Stage 2.4:
- `GET /price/{sku}` — single lookup with `querySingle` (seq scan, `WHERE sku = $1 AND region = 'eu' ORDER BY valid_from DESC LIMIT 1`).
- `POST /prices` — batch, body `{"skus":[...]}`, single `WHERE sku = ANY($1)` query, returns `{"prices":{"SKU-...":1234,...}}`.
- `/healthz` → 204, filtered from tracing.
- Mux wrapped in `otelhttp.NewHandler(mux, "pricing-svc")`.
- All DB calls use `r.Context()`.

- [ ] **Step 3: Create `services/pricing-svc/main.go`**

`signal.NotifyContext` → `otelinit.Setup("pricing-svc")` → `db.Open` → register handler → `http.Server{Addr: ":8081"}` → graceful shutdown on SIGTERM (5s timeout).

- [ ] **Step 4: Run `go mod tidy` and verify compilation**

```bash
cd services/pricing-svc && go mod tidy && go build .
```

- [ ] **Step 5: Create `services/pricing-svc/Dockerfile`**

Multi-stage: builder `golang:1.24` → `CGO_ENABLED=0 go build -o /pricing-svc .` → final `gcr.io/distroless/static-debian12:nonroot`, `COPY --from=builder /pricing-svc /pricing-svc`, `USER nonroot`, `ENTRYPOINT ["/pricing-svc"]`.

- [ ] **Step 6: Build and verify pricing-svc container starts**

```bash
docker compose up -d --build pricing-svc
sleep 10
curl -fsS http://localhost:8081/healthz  # expect 204
curl -fsS -X POST http://localhost:8081/prices \
  -H 'Content-Type: application/json' \
  -d '{"skus":["SKU-0000001","SKU-0000002"]}' | jq .
```

Expected: 204 from healthz, JSON prices response.

- [ ] **Step 7: Verify telemetry in Grafana**

Check Loki: `{service_name="pricing-svc"}` — should show JSON logs with `trace_id`.
Check Tempo: `{ resource.service.name = "pricing-svc" }` — should show traces with HTTP + DB spans.

If `trace_id` is missing from logs, fix `otelinit` before proceeding.

- [ ] **Step 8: Commit**

```bash
git add services/pricing-svc/
git commit -m "feat(pricing-svc): db, handler, main, dockerfile — verified with telemetry"
```

---

### Task 5: checkout-svc — Go Module + OTel Init

**Files:**
- Create: `services/checkout-svc/go.mod`
- Create: `services/checkout-svc/internal/otelinit/otelinit.go`

- [ ] **Step 1: Create `services/checkout-svc/go.mod`**

Same dependency versions as pricing-svc. Module `example.com/demo/checkout`. Add `go.opentelemetry.io/otel/metric` for the metric API used in transport.go and handler.

- [ ] **Step 2: Create `services/checkout-svc/internal/otelinit/otelinit.go`**

Identical to pricing-svc's otelinit (duplicated per INSTRUCTIONS.md — "same package as checkout-svc; fine to duplicate").

- [ ] **Step 3: Run `go mod tidy` and verify**

```bash
cd services/checkout-svc && go mod tidy && go build ./internal/otelinit/
```

- [ ] **Step 4: Commit**

```bash
git add services/checkout-svc/
git commit -m "feat(checkout-svc): go module and otelinit package"
```

---

### Task 6: checkout-svc — Transport + Handler + Main + Dockerfile

**Files:**
- Create: `services/checkout-svc/internal/httpx/transport.go`
- Create: `services/checkout-svc/internal/handler/checkout.go`
- Create: `services/checkout-svc/main.go`
- Create: `services/checkout-svc/Dockerfile`

- [ ] **Step 1: Create `services/checkout-svc/internal/httpx/transport.go`**

Package `httpx`. Two components per INSTRUCTIONS.md Stage 3.1:

`func BaseTransport() *http.Transport` — deliberately small pool: `MaxConnsPerHost: 20`, `MaxIdleConnsPerHost: 20`, `ForceAttemptHTTP2: false`.

`type MeteringTransport struct` with semaphore channel, 4 OTel metrics (`http.client.pool.in_flight`, `http.client.pool.queue_depth`, `http.client.pool.acquire_wait`, `http.client.pool.exhausted_total`). `RoundTrip` method tracks queue depth, records acquire wait, logs smoking-gun "pricing pool exhausted" on context cancellation, logs warning on >250ms waits.

`func NewMeteringTransport(inner http.RoundTripper, max int) *MeteringTransport` — creates metrics from `otel.Meter("checkout-svc/httpx")`.

- [ ] **Step 2: Create `services/checkout-svc/internal/handler/checkout.go`**

Package `handler`. Struct `Service` with `httpClient *http.Client`, `buggyNPlus1 bool`, `tracer`, `ordersTotal` counter.

`Checkout` handler per INSTRUCTIONS.md Stage 3.2:
- If `buggyNPlus1`: loop per cart line → `fetchPrice(ctx, sku)` (individual GET to pricing-svc `/price/{sku}`).
- Else: collect SKUs → `fetchPricesBatch(ctx, skus)` (single POST to `/prices`).
- Record `orders_total{status=ok}` on success.

Helper methods `fetchPrice` and `fetchPricesBatch` make HTTP calls to pricing-svc using the instrumented client.

- [ ] **Step 3: Create `services/checkout-svc/main.go`**

Read `BUGGY_NPLUS1` env once at startup. Build HTTP client: `otelhttp.NewTransport(httpx.NewMeteringTransport(httpx.BaseTransport(), 20))` with 2s timeout. Register `/checkout` and `/healthz`. Server on `:8080`. Custom metrics: `orders_total{status}`, `checkout_duration{path}`.

- [ ] **Step 4: Run `go mod tidy` and verify compilation**

```bash
cd services/checkout-svc && go mod tidy && go build .
```

- [ ] **Step 5: Create `services/checkout-svc/Dockerfile`**

Same pattern as pricing-svc: multi-stage, distroless, nonroot.

- [ ] **Step 6: Build and verify checkout-svc (BUGGY_NPLUS1=false)**

```bash
BUGGY_NPLUS1=false docker compose up -d --build checkout-svc
sleep 5
curl -X POST http://localhost:8080/checkout \
  -H 'Content-Type: application/json' \
  -d '{"lines":[{"sku":"SKU-0000001","qty":1},{"sku":"SKU-0000002","qty":1}]}'
```

Expected: 200, ~50-100ms latency.

- [ ] **Step 7: Verify traces in Grafana**

Tempo: `{ resource.service.name = "checkout-svc" }` — should show a single span calling pricing-svc once (batch path).

- [ ] **Step 8: Commit**

```bash
git add services/checkout-svc/
git commit -m "feat(checkout-svc): transport, handler, main, dockerfile — verified"
```

---

### Task 7: Full Stack Integration + Load Test

**Files:**
- No new files — all created in previous tasks.

- [ ] **Step 1: Start full stack**

```bash
docker compose up -d --build
```

All 5 services should start. Check `docker compose ps` — all should be running/healthy.

- [ ] **Step 2: Run verify-stack.sh**

```bash
./scripts/verify-stack.sh
```

Expected: exits 0 with all 6 checks passing.

- [ ] **Step 3: Let loadgen run for 2 minutes, check baseline telemetry**

Check Grafana:
- Loki: logs from both services
- Prometheus: `rate(http_server_request_duration_seconds_count{service_name="checkout-svc"}[1m])` shows ~20 req/s
- Tempo: traces show batch calls (1 span to pricing per checkout)

- [ ] **Step 4: Trigger the incident**

```bash
./scripts/trigger-incident.sh
```

Wait 60-90 seconds.

- [ ] **Step 5: Verify incident symptoms**

Check Grafana:
- Loki: `{service_name="checkout-svc"} |~ "pool exhausted"` — smoking-gun logs appear
- Prometheus: `http_client_pool_queue_depth{service_name="checkout-svc"}` spikes
- Tempo: `{ resource.service.name = "checkout-svc" && duration > 1s }` — slow traces with 10 child spans to pricing

- [ ] **Step 6: Commit any fixes**

If anything needed fixing during integration, commit now.

```bash
git add -A
git commit -m "fix: integration fixes from full-stack verification"
```

---

### Task 8: Grafana Service Account + Final Verification

**Files:**
- No new files.

- [ ] **Step 1: Run setup-grafana.sh**

```bash
./scripts/setup-grafana.sh
```

Copy the token into `.env` replacing `GRAFANA_TOKEN=glsa_replace_me`.

- [ ] **Step 2: Verify MCP connection**

Open Claude Code in the repo, run `/mcp` to verify `grafana` MCP loads without errors.

- [ ] **Step 3: Reset and run final checklist**

```bash
./scripts/reset.sh
```

Wait for baseline traffic. Then `./scripts/trigger-incident.sh`. Verify the full investigation narrative works:
1. PromQL shows p99 cliff
2. TraceQL finds slow trace
3. Loki pivot via trace_id
4. "pool exhausted" smoking gun
5. Slow Postgres spans (missing index)

- [ ] **Step 4: Final commit**

```bash
git add -A
git commit -m "feat: complete incident demo — verified end-to-end"
```

---

## Verification Summary

After all tasks, these must be true:
- `docker compose up -d` brings up the entire stack from fresh clone in <90s
- `./scripts/verify-stack.sh` exits 0
- Claude Code session loads Grafana MCP with no errors
- Agent can trace the full incident narrative (N+1 → pool exhaustion → missing index)
- Sub-agents run on Haiku, orchestrator on default model
