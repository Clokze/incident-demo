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
{service_name="checkout-svc"} |~ "(?i)pool exhausted|pool acquire slow"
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
