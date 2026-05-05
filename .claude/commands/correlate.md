---
description: Given a trace_id, pull every log line that shares it across all services.
argument-hint: <trace_id>
---

Correlate trace `$1`:

1. `query_loki_logs` with `{service_namespace="demo"} | trace_id="$1"` over the
   last hour. Sort ascending by timestamp.
2. `get_trace` for `$1` — list spans top-down with durations.
3. Output as a single timeline: each row is `<timestamp> <service> <span|log> <message>`.
