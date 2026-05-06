# Demo Runbook — iPad Reference

**Open on iPad in landscape next to laptop. Don't scroll during the demo — sections are sized to fit one screen at a time.**

---

## Time budget

12 minutes total. If you're at 8 minutes and still on Beat 2, **skip to Beat 5**. The synthesis paragraph is the payoff; everything else is setup.

| Beat | Target | Hard cap |
|---|---|---|
| 1. Setup the scene | 0:30 | 1:00 |
| 2. Triage prompt | 3:00 | 4:00 |
| 3. Slow trace + pivot | 1:00 | 2:00 |
| 4. Smoking gun in logs | 2:00 | 3:00 |
| 5. Synthesis | 2:00 | 2:30 |
| 6. Close | 1:00 | 1:30 |

---

## Day-of decision: when to trigger the incident

Decide before walking on stage. Stick with the choice — don't switch mid-talk.

### Option A — Pre-triggered (default, lower risk)

**5 minutes before going on:** run `./scripts/trigger-incident.sh` from a side terminal. Verify in Grafana that `http_client_pool_queue_depth{service_name="checkout-svc"}` is climbing and "pool acquire slow" logs are appearing in Loki before walking on.

**Pros:** No live config flip. Symptom is fully manifest by demo time. Pool saturation guaranteed.

**Cons:** Less dramatic. You can't say "watch what happens when the deploy lands."

**Use this if:** you're nervous, the venue Wi-Fi is sketchy, or it's the first time giving the talk.

### Option B — Triggered live

After Beat 1 ("Setup the scene"), in a side terminal: `./scripts/trigger-incident.sh`. Then wait ~90 seconds for pool saturation to build before running Beat 2.

**Pros:** Audience sees the cliff form in real time. More memorable.

**Cons:** Adds 90 seconds of dead air or filler talking. If the trigger script fails for any reason, you're stuck.

**Use this if:** you've given the talk before, the venue is solid, and you have a confident filler story to tell during the 90 seconds (suggestion: explain the architecture while waiting).

**Either way:** the recovery is the same — fall back to the backup video (see "Things will go wrong" at the end).

---

## Pre-flight (done 30 minutes before going on)

Tick these off before leaving the green room. If any fails, fix or fall back to backup video.

- [ ] `docker compose ps` — all 5 services up (lgtm, postgres, pricing-svc, checkout-svc, loadgen)
- [ ] `./scripts/verify-stack.sh` — exits 0
- [ ] Grafana open at `http://localhost:3000` (anonymous Editor, no login needed)
- [ ] Grafana tab 1: Explore -> Loki datasource pre-selected
- [ ] Grafana tab 2: Explore -> Tempo datasource
- [ ] Terminal 1 (the demo terminal): clean, large font (18pt+), `claude` already launched in the demo repo, `/mcp` confirms grafana MCP loaded with tools listed
- [ ] Terminal 2 (rescue terminal): hidden behind, ready with `claude --resume <session-id>` of a known-good rehearsal
- [ ] Backup video on USB drive AND on local disk
- [ ] Phone in airplane mode
- [ ] Slack/email/notifications killed
- [ ] Verify baseline traffic is running: k6 loadgen doing 20 req/s (check `docker compose logs loadgen | tail -3`)
- [ ] **If Option A:** trigger incident now. Wait 90 seconds. Verify in Grafana: `http_client_pool_queue_depth` > 30, and Loki shows `{service_name="checkout-svc"} |= "pool acquire slow"` results.

---

## The demo, beat by beat

### Beat 1 — Setup the scene (30 seconds)

**You say:**
> "Here's a fresh terminal in the demo repo. Two Go microservices — checkout calls pricing — both sending traces, metrics, and logs to a local Grafana stack via OpenTelemetry. Claude Code has the Grafana MCP server loaded. Let me show you."

**You do:**
- In Claude Code: type `/mcp` and Enter.
- Audience sees the grafana MCP listed with its tool inventory (query_prometheus, query_loki_logs, etc).

**Then:**
> "Pretend my pager just went off. Checkout latency is through the roof. I have no idea what's wrong. I'm going to ask one question."

**If Option B (live trigger):** in side terminal, run `./scripts/trigger-incident.sh`. Then say:
> "And while we wait — a deploy just landed. version 1.1.0. Something's about to break."
>
> *(Use the 90 seconds to walk through the architecture verbally: checkout-svc accepts carts, calls pricing-svc per SKU, pricing hits Postgres with a 2M-row prices table. Don't flip slides. Beat 2 starts when you confirm pool queue depth is climbing in Grafana.)*

---

### Beat 2 — Triage (3:00)

**Verbatim prompt:**

```
Something is wrong with checkout-svc. Use the grafana MCP to triage:
get golden signals over the last 30 minutes compared to the previous hour.
Find the top error patterns in logs. Identify the slowest representative
trace. Tell me what you'd investigate next.
```

**Intent:** Trigger the full triage workflow. The agent dispatches three sub-agents in parallel (metrics-analyst, log-analyst, trace-analyst).

**What the audience should see (tested — this is what actually happens):**
- Three sub-agents dispatched in parallel: `metrics-analyst`, `log-analyst`, `trace-analyst`. The collapsed summary line shows `3 agents finished` with tool use counts.
- The trace-analyst sub-agent will **fail to find Tempo tools** in MCP — this is expected. The orchestrator falls back to querying Tempo directly via `curl` to `localhost:3200`.
- A summary table with golden signals: p99 at 10s, error rate 99.8% (502s), pool queue depth 20-99.
- The two log error signatures: "failed to fetch prices" (ERROR) and "pricing pool acquire slow" (WARN) with `queue_depth=20`, `waited_ms` up to 1747.
- Slowest trace with `fetchPricesNPlus1` → sequential `fetchPrice` spans.

**Tested timing:** ~2 min 55 sec. Usually lands under 3 minutes.

**You narrate, don't read:**
> "It dispatched three sub-agents in parallel — one for metrics, one for logs, one for traces. Each runs in its own context so the orchestrator doesn't blow through its context window. Watch the summary roll in."

**After the trace-analyst fallback:**
> "The trace sub-agent couldn't find the Tempo tools — so the orchestrator fell back to querying Tempo's HTTP API directly. That's the agent adapting in real time."

**Common stalls:**
- *Agent picks the wrong time range.* Let it finish — it'll adjust.
- *Agent dumps raw metric results without summarizing.* Let it finish, it usually summarizes at the end.
- *Trace sub-agent fails and agent uses curl.* This is the expected path. Don't worry about it — narrate it as adaptive behavior.

**Bail-out:** if past 4:00, prompt: `Skip the rest. Show me the slowest trace_id from Tempo for checkout-svc in the last 15 minutes.` Jump to Beat 3.

---

### Beat 3 — Slow trace + manual Grafana click (1:00)

**Verbatim prompt:**

```
Pull the slowest trace from the last 15 minutes for checkout-svc.
List the spans in order with their durations and parent service.
```

**Intent:** Get the agent to surface a trace_id with a full span breakdown.

**What audience actually sees (tested):**
- Agent runs a single `curl` to Tempo's search API, then fetches the slowest trace.
- A table showing all spans sorted by duration. Version `1.1.0-buggy` visible on every span.
- Root span: `checkout-svc` at 5-11 seconds
- `fetchPricesNPlus1` wrapping 4-10 sequential `fetchPrice` calls (depends on SKU dedup — cart has 10 lines but random SKUs may repeat)
- Each `fetchPrice` at 1-2 seconds (pool wait + query time)
- Two spans often hit exactly 2001ms — the 2-second client timeout
- `pricing-svc` spans showing `sql.conn.query` at 373-593ms — the unindexed seq scan
- Gap between `fetchPrice` duration and `sql.conn.query` is pool queue wait (800-1400ms)

**Tested timing:** ~34 seconds.

**MANUAL GRAFANA CLICK (the visual punch):**

After the agent prints the trace breakdown, switch to Grafana tab 2 (Tempo Explore).

- Paste the trace_id.
- Hit Enter.
- Wait for the waterfall to render.

**You say:**
> "Same data the agent just described. Sequential calls to pricing-svc — you can see them stacked in the waterfall. Each one waiting for a pool slot, then doing a full table scan. The agent wrote the conclusion — but the waterfall makes it visceral."

This is a 20-second beat. **Do not click around the trace exploring spans.** Switch back to terminal.

**Copy the trace_id to clipboard before switching back** — you need it in Beat 4.

---

### Beat 4 — Smoking gun (2:00)

**Verbatim prompt** (paste the trace_id from clipboard):

```
Pull every Loki log line with trace_id="<paste>" across all services.
Sort ascending by timestamp. Highlight any error or warning lines.
```

**Intent:** Pivot from trace to logs via trace_id correlation. The agent finds the "pool acquire slow" warning lines with `waited_ms` and `queue_depth` fields.

**What audience sees:**
- LogQL query: `{service_namespace="demo"} | trace_id="..."`
- Log lines sorted chronologically, showing:
  - WARN: "pricing pool acquire slow" with `waited_ms=1700`, `queue_depth=20`
  - ERROR: "failed to fetch prices" with `Client.Timeout exceeded while awaiting headers`

**You say:**
> "There's the smoking gun. `pool acquire slow`, waited 1700 milliseconds, queue depth maxed at 20. Twenty connections, two hundred requests per second trying to get through. The agent didn't have to grep — it followed the trace_id. Metrics told us *something* was slow. The trace told us *what* was slow. The logs tell us *why*."

**Optional Grafana click (only if under 9 minutes cumulative):**

Switch to Grafana tab 1 (Loki). Run:
```
{service_name="checkout-svc"} |= "pool acquire slow"
```
Show the log lines. **5 seconds, then back to terminal.**

---

### Beat 5 — Synthesis (2:00)

**Verbatim prompt:**

```
Write the opening paragraph of the postmortem. Identify the immediate
cause, the contributing factor, and what made the system vulnerable.
Cite the specific queries and trace_id you used as evidence.
```

**Intent:** The payoff. The agent writes a paragraph that names everything.

**What actually came out (tested):**
The agent produced a single dense paragraph that named:
- The deploy of `1.1.0-buggy` introducing `fetchPricesNPlus1`
- The N+1 math: 20 req/s x 10 carts = 200 calls against 20-slot pool
- Pool queue depth 55-99 citing the PromQL metric
- Acquire wait 1747ms citing the Loki log with exact field values
- p99 climbing from ~100ms to 10s citing the histogram_quantile query
- The representative trace_id and its 6.97s duration
- The gap between fetchPrice time and sql.conn.query time as pool wait evidence
- Missing index on `prices(sku)` as contributing factor — invisible under batch, fatal under N+1
- The vulnerability: tight pool + unindexed table + feature flag without load testing

**You read the paragraph aloud, slowly.** Don't paraphrase. The whole point is that the agent's words *are* the deliverable.

**You say after reading:**
> "That's a postmortem opening paragraph. From a pager going off to that paragraph took about three minutes of agent time and zero minutes of mine. I'd still review every claim — it might be wrong. But I wouldn't have to write it from scratch. The transcript is my audit trail."

---

### Beat 6 — Close (1:00)

**You say:**
> "Three things to take away."
>
> "First — what you just watched was investigation, not remediation. The agent never touched anything. Read-only MCP, permission hooks blocking destructive commands, Editor service account with no write tools."
>
> "Second — the correlation pivot. Metrics to traces to logs, joined by trace_id. That's not magic — that's OpenTelemetry doing what it was designed to do. The agent just knows to follow the thread."
>
> "Third — every log line you saw was in the agent's context. If an attacker had logged a prompt-injection string into that application, it'd be sitting right in the agent's window. We'll come back to that in three slides."

Switch back to slide deck.

---

## Things will go wrong

**Decision tree, top to bottom:**

| Symptom | Action |
|---|---|
| Agent stalls > 30s on a single tool call | Ctrl+C. Say "network latency." Re-prompt with: `Try again. Query prometheus directly for http_client_pool_queue_depth{service_name="checkout-svc"}` |
| Tool call returns auth error or 401 | Token expired or Grafana restarted. Ctrl+C, narrate: "the service account token expired — this is exactly why we use short-lived tokens." Switch to backup video. |
| Trace sub-agent can't find Tempo tools | **This is expected.** The orchestrator will fall back to `curl` against the Tempo HTTP API. Narrate it as adaptive behavior, not a failure. |
| Grafana shows "no data" in Explore | LGTM container may have restarted. Check `docker compose ps`. If unhealthy, switch to backup video. |
| Agent confidently states wrong root cause | Don't correct mid-flow. Note it. Address in Beat 6: "Did you catch that? It said X. That's actually wrong. This is why the transcript matters — you read it critically." Turns failure into teaching moment. |
| k6 loadgen stopped / not generating traffic | `docker compose restart loadgen`. If no pool saturation after 90s, switch to backup video. |
| Agent goes down wrong path for > 60s | Ctrl+C. Re-prompt with explicit direction: `Skip that. The pool metrics are the key signal. Query http_client_pool_queue_depth and http_client_pool_acquire_wait for checkout-svc.` |
| Pool exhaustion logs not appearing | The "pool acquire slow" warnings ARE the smoking gun. If neither slow nor exhausted logs appear, the incident hasn't built up enough. Wait longer or say "the saturation is still building" and show the queue_depth metric climbing instead. |
| MCP server fails to connect | Run `/mcp`, select Reconnect. If still fails, check: is Grafana up? (`curl localhost:3000/api/health`). Is the token valid? Recreate with `./scripts/setup-grafana.sh` and update `.env`. Restart Claude Code. |
| Total demo failure | Switch to backup video. Narrate over it. The audience won't hold it against you — they'll hold it against you if you flail. |

**Backup video shortcut:** Cmd+Tab to the video player (pre-loaded, paused on first frame). Play. Narrate as if it's live. The video runs ~9 minutes — leaves time for Beat 6.

**The rescue session:** in terminal 2, `claude --resume <session-id>` jumps to a checkpoint of a known-good rehearsal. Each beat has its own resume point — see `~/demo/RESUME_IDS.txt` for the four checkpoint IDs.

---

## Key system details (for when the audience asks)

| Component | Detail |
|---|---|
| Services | `checkout-svc` (:8080) -> `pricing-svc` (:8081) -> Postgres |
| The bug | Version 1.1.0 switched from batch pricing call to per-SKU (N+1) |
| Pool limit | `MaxConnsPerHost: 20` in checkout-svc HTTP transport |
| Why it saturates | 20 req/s x 10 SKUs = 200 calls/s, each taking ~250ms = 50 concurrent needed, only 20 available |
| Contributing factor | No index on `prices(sku)` — 2M-row seq scan takes 250-600ms per query |
| Why it was hidden | Batch path does 1 query with `ANY($1)` — same seq scan but only once per checkout |
| Telemetry stack | Grafana otel-lgtm (Loki + Grafana + Tempo + Prometheus all-in-one) |
| OTel export | OTLP HTTP/protobuf to port 4318, cumulative temporality metrics |
| Agent access | mcp-grafana with `--disable-write`, Editor service account (for Explore access), permission hooks blocking destructive commands |
| Load generator | k6 at 20 req/s, 10-line carts, constant-arrival-rate for 60 minutes |
| Tempo access | MCP doesn't expose Tempo tools; agent falls back to `curl localhost:3200/api/search` |
| Trace shape | `fetchPricesNPlus1` -> 4-10 `fetchPrice` spans (depends on SKU dedup), each 1-2s |
| Client timeout | 2 seconds — fetchPrice spans often hit exactly 2001ms |

---

## Cheat sheet — copy-paste prompts

In case you forget the script. All four prompts on one screen.

### Prompt 1 — Triage
```
Something is wrong with checkout-svc. Use the grafana MCP to triage:
get golden signals over the last 30 minutes compared to the previous hour.
Find the top error patterns in logs. Identify the slowest representative
trace. Tell me what you'd investigate next.
```

### Prompt 2 — Slow trace
```
Pull the slowest trace from the last 15 minutes for checkout-svc.
List the spans in order with their durations and parent service.
```

### Prompt 3 — Smoking gun (paste trace_id)
```
Pull every Loki log line with trace_id="PASTE_HERE" across all services.
Sort ascending by timestamp. Highlight any error or warning lines.
```

### Prompt 4 — Synthesis
```
Write the opening paragraph of the postmortem. Identify the immediate
cause, the contributing factor, and what made the system vulnerable.
Cite the specific queries and trace_id you used as evidence.
```

---

## Recovery prompts (when the agent goes off-track)

### Force metrics focus
```
Stop. Query prometheus for these three metrics over the last 15 minutes:
1. histogram_quantile(0.99, sum by (le) (rate(http_server_request_duration_seconds_bucket{service_name="checkout-svc"}[5m])))
2. http_client_pool_queue_depth{service_name="checkout-svc"}
3. rate(http_client_pool_exhausted_total{service_name="checkout-svc"}[1m])
```

### Force trace search
```
Search Tempo: { resource.service.name = "checkout-svc" && duration > 2s }
Get the slowest trace and list its spans.
```

### Force log pivot
```
Query Loki: {service_name="checkout-svc"} |= "pool acquire slow"
Show me the last 10 entries with their trace_ids and waited_ms values.
```

### Force conclusion
```
Based on everything we've seen: the p99 spike, the pool queue depth at 50+,
the N+1 trace pattern, and the "pool acquire slow" logs — write the
postmortem paragraph now.
```

---

## The single thing you must not forget

> Read the synthesis paragraph aloud, slowly, in Beat 5.
>
> The agent's paragraph IS the deliverable. The whole talk hinges on
> the audience hearing those sentences spoken in your voice.
