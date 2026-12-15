# ADR-0008: Observe through wide events, alert on an SLO's burn rate, and trace through sampling collectors

- **Status:** Accepted
- **Date:** 2026-12-12
- **Related:** issue #4; ADR-0004 (the breaker these alerts watch); `infra/slo.tf`, `infra/alerts.tf`, `infra/dashboard.tf`, `infra/collector.yaml`, `node/otelcol-home.yaml`, `load/chat.js`

## Context

The gateway has two backends with very different failure modes: a CPU-only
model at home behind a WireGuard tunnel, and Bedrock. The questions that
matter cross both: did the client get an answer, from where, how fast, at
what cost, and if not, why. One person operates it, so alerts must be rare
and mean something, and every component must be cheap enough to leave
running.

Facts that shaped the choices, several found only by building and testing:

- CloudWatch metric filters can read JSON log events directly, with
  `$.['dotted.key']` for flat dotted keys. Logs Insights can query the same
  events ad hoc.
- CloudWatch alarms evaluate fixed periods; metric math has no moving sum.
  A "1 hour window" is the last full hour-long period, not a sliding hour.
- The ADOT collector (v0.51.0) has `attributes`, `filter` and
  `tail_sampling`, but no `transform` processor, so it can delete attributes
  by key pattern but cannot rewrite values. The upstream contrib collector
  has `transform`.
- The EMF exporter turns OpenTelemetry *sums* into per-interval deltas: a
  steady 1 (Ollama up) was exported as 0 until converted to a gauge.
- The load balancer checks `/healthz` every 15 s. Traced, those checks
  outnumbered real requests in X-Ray within minutes.
- This account's Bedrock quota for Claude Haiku 4.5 (cross-region) is
  **10 requests a minute**, set below the AWS default of 10,000, and the
  Service Quotas API won't take a request below the default (a support case
  is needed). Found by the first k6 steady run: 18 requests a minute to
  Bedrock, 43 throttled.
- A hybrid SSM node has no access keys. The agent rotates short-lived
  credentials for its role in `/root/.aws/credentials`; an SDK reading that
  file directly caches the first set until it expires.

## Decision

**Wide events are the source of truth.** Each request writes one JSON
"main" event with everything known about it: route and reason, backend,
model, tokens, timings, Ollama's own timings, the API key's ID, the trace
ID, and since 2026-12-12 `error.type` and `error.message` for failures.
Metrics and dashboards are derived from these events (metric filters and
Logs Insights queries), not instrumented separately. Prompt and answer
text are never logged.

**One SLO, alerted on burn rate.** 99% of chat requests answered without a
server error, over 30 days. 4xx answers and requests Bedrock rescued count
as good: the SLO measures what clients get. Throttling counts as bad: it is
the gateway's capacity that fell short. Alerts follow the multiwindow,
multi-burn-rate pattern[^sre-workbook]: fast (14.4x, 1 h and 5 min windows)
and slow (6x, 6 h and 30 min), each a composite alarm needing both windows.
A third alarm fires when the home breaker opens in each of 3 consecutive
minutes. All three email one SNS topic when they fire and when they clear.

**Traces go through a collector, sampled at the tail.** The gateway exports
every span over OTLP to an ADOT collector beside it in the task, which
drops health checks, deletes header, prompt and completion attributes
should any appear, keeps every error trace, every trace over 10 s and 20%
of the rest[^otel-sampling], and sends them to X-Ray. The collector is not
essential to the task: if it dies, the gateway keeps serving.

**The home node reports on itself.** An upstream OpenTelemetry collector on
the ThinkCentre sends five metrics (load, memory, disk, Ollama up, Ollama
response time) to CloudWatch through EMF[^emf], declared one by one so
nothing else becomes a billed metric. It takes the SSM agent's rotating
credentials through a `credential_process` helper that reports a 5-minute
expiry, so the SDK re-reads them.

**Load tests stay inside the quota they found.** `load/chat.js` (k6) has a
steady scenario (1 request/s, every tenth to Bedrock) and a burn scenario
that pins clients to the home model while it is down, to prove the fast
burn alert end to end.

## Consequences

- One event per request answers most questions in one query, and a new
  question needs no new code: the dashboard's log panels and the saved
  queries were all written after the fact. The cost is log volume (about
  1-2 KB per request) and discipline: anything not put on the event is lost.
- Alerts are rare and specific. Verified live: a real Ollama outage emailed
  "home node down" in about 3 minutes and the all-clear 2 minutes after
  recovery; the burn test fired the fast-burn alert during the run and
  cleared about 6 minutes after; real Bedrock throttling fired the slow-burn
  alert with nobody scripting it.
- Fixed periods make an alarm up to one period late (the 6 h window most of
  all). Acceptable for one operator; documented in `infra/slo.tf`.
- Tail sampling needs the whole trace in one collector, which holds because
  each task has its own and a request never spans tasks. With more than one
  service, sampling would need a shared collector tier.
- Redaction in ADOT is by key, not value. A key in a value would not be
  caught there; the gateway never puts one on a span, and tests assert that neither the
  main event nor the span carries prompt text.
- Throttling now answers 503 with `Retry-After: 10` instead of 502, which
  OpenAI clients wait on and retry.
- **Failover capacity is 10 requests a minute** until the quota rises. With
  the home node down, everything goes to Bedrock; two people in editors can
  exceed that. The alerts will say so, but they can't add capacity.
- Running cost of the observability: about $1.50/month for the home
  metrics, X-Ray within its free tier at this volume, log storage in cents.
  The collector sidecar shares the task's 0.25 vCPU and 512 MB.

## Alternatives considered

- **Classic metrics instrumented in code (counters, histograms).** Cheaper
  per request, but each new question needs a code change and a deploy, and
  pre-aggregated metrics can't be broken down by a dimension nobody thought
  of. The wide events already carry everything; deriving metrics from them
  keeps one source of truth.
- **Alerting on raw thresholds** (error rate above X% for 5 minutes). Simple,
  but either noisy (pages on a blip) or slow (misses a slow leak). Burn
  rates tie alert urgency to how fast the budget is going.
- **Head sampling in the SDK.** Decides before the outcome is known, so it
  keeps a random 20% of errors and slow requests instead of all of them.
- **Exporting from the gateway straight to X-Ray.** No sampling decision
  after the fact, no redaction step, and the export work in the request
  path. The sidecar costs a container's memory and one more thing to pin.
- **The CloudWatch agent on the home node.** It can read SSM hybrid
  credentials natively, but it is AWS-only and less flexible; the OTel
  collector matches the gateway side and could send elsewhere later.
- **A cron job restarting the home collector** to pick up rotated
  credentials. Simpler than `credential_process`, but loses data on each
  restart and fails silently if the timing drifts.
- **Requesting the Bedrock quota through Service Quotas.** Refused by the
  API (requests must exceed the default). Filed as a support case instead;
  the system is designed and documented to work at 10 a minute meanwhile.

[^sre-workbook]: Google, *The Site Reliability Workbook*, chapter 5, "Alerting on SLOs". https://sre.google/workbook/alerting-on-slos/
[^otel-sampling]: OpenTelemetry, "Sampling". https://opentelemetry.io/docs/concepts/sampling/
[^emf]: AWS, "Specification: Embedded metric format". https://docs.aws.amazon.com/AmazonCloudWatch/latest/monitoring/CloudWatch_Embedded_Metric_Format_Specification.html
