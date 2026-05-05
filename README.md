# Incident Response Demo with Claude Code + Grafana Stack

A hands-on demo environment for practicing incident response using Claude Code's
agentic investigation capabilities against a fully instrumented microservice stack.

## Architecture

```
checkout-svc (:8080) --> pricing-svc (:8081) --> Postgres
       |                        |
       +--- OTel SDK -----------+--- OTel SDK
                    |
              Grafana LGTM
         (Loki + Tempo + Prometheus + Grafana)
```

- **checkout-svc** — HTTP service that accepts checkout requests and fans out
  price lookups to `pricing-svc`.
- **pricing-svc** — Postgres-backed price lookup service. SKU queries hit the
  `prices` table (intentionally missing an index on `sku`).
- Both services are instrumented with OpenTelemetry (logs via `otelslog`,
  metrics, and traces) and export to the Grafana LGTM stack.

## Prerequisites

- Docker (with Compose v2)
- Go 1.24+
- `uv` or `uvx` (for the `mcp-grafana` MCP server)
- Claude Code CLI

## Setup

```bash
# 1. Create your .env
cp .env.example .env

# 2. Start the stack
docker compose up -d

# 3. Create a Grafana service account token for Claude Code
./scripts/setup-grafana.sh
# Copy the GRAFANA_TOKEN value into your .env

# 4. Verify everything is healthy
./scripts/verify-stack.sh
```

## Demo Workflow

1. **Baseline traffic (30 min):** After `docker compose up -d`, the k6 load
   generator sends steady traffic at 20 req/s. Let it run for ~30 minutes to
   build a baseline in Prometheus, Loki, and Tempo.

2. **Trigger the incident:**
   ```bash
   ./scripts/trigger-incident.sh
   ```
   This flips `BUGGY_NPLUS1=true` and recreates `checkout-svc` with version
   `1.1.0-buggy`. The service now makes N+1 HTTP calls to `pricing-svc` per
   checkout, exhausting connection pools.

3. **Investigate with Claude Code:**
   ```bash
   claude
   # Then use: /triage checkout-svc
   ```
   Claude Code connects to Grafana via the MCP server and uses sub-agents
   (log-analyst, metrics-analyst, trace-analyst) to diagnose the issue.

## Reset

To wipe all telemetry data and start fresh:

```bash
./scripts/reset.sh
```
