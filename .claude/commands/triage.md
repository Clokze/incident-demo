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
