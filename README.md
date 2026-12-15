# hybrid-model-gateway

![status: proof of concept](https://img.shields.io/badge/status-proof%20of%20concept-orange)

**Proof of concept.** An OpenAI-compatible gateway on AWS that makes a coding
model running on a home server reachable from anywhere, routes each request
to the cheapest model likely to serve it, and makes every request observable
end to end.

This is a trial: something worth exploring, building out and iterating on.
Expect breaking changes until `v1.0.0`; releases are tagged `v0.x`.

## What it does

- **Reach a home model safely.** A coding model on a home server (a Lenovo
  ThinkCentre M710q running Ubuntu Server and Ollama, CPU only) is reachable
  through an outbound-only WireGuard tunnel to a relay in AWS. Nothing at
  home accepts inbound connections.
- **Route by policy.** A rule-based router sends short prompts to the home
  model, and long prompts, or any request while the home node is unhealthy,
  to Amazon Bedrock. This is the hybrid, cost-aware routing pattern
  studied in [^hybrid-llm], [^routellm] and [^frugalgpt]; learned routing is
  future work.
- **Observe everything.** One wide event per request [^obs-eng] following
  the OpenTelemetry GenAI semantic conventions [^otel-genai], prompt text
  kept out of logs and traces, cost derived at query time, an SLO with
  multiwindow, multi-burn-rate alerts by email [^sre-workbook], and
  tail-sampled traces in X-Ray. A collector on the home node reports its
  health too. Every request is also kept as Parquet in S3 and queried with
  Athena, and a self-hosted Grafana shows it all on one page. See [ADR-0008](docs/adr/0008-observability-wide-events-slo-and-two-collectors.md)
  and ADRs 0009 to 0012.
- **Explain what happened.** Every request's event says, in one plain
  English sentence, what happened and why: served, rerouted, recovered
  (something failed and the client still got an answer), failed, refused
  or client left, with the cause from a short, fixed list rather than a
  raw error ([ADR-0015](docs/adr/0015-plain-english-outcomes-computed-at-the-source.md)).
  `hmg-ask` traces a request from the laptop to the last word of the
  answer ([ADR-0016](docs/adr/0016-trace-the-full-path-from-the-client.md)).

The OpenTelemetry GenAI conventions are still marked *Development*, not
stable [^otel-genai]. This project pins the version it follows.

## Status

Live at `https://api.hmg.studioelif.dev/v1` (keys are issued by hand).

| Area | State |
|---|---|
| Gateway (Go): chat completions, streaming, routing, circuit breaker, API keys | done |
| Home node: Ubuntu Server, Ollama (Qwen3-Coder 30B), WireGuard, firewall, SSM | done |
| Infrastructure (Terraform): VPC, relay, ECS Fargate, ALB, DNS, DynamoDB | done |
| Observability: wide events, saved queries, SLO alerts, dashboard, X-Ray, k6 | done |
| Request history: Parquet in S3 through Firehose, queried with Athena | done |
| Grafana at `grafana.hmg.studioelif.dev`: live and history dashboards, as code | done |
| Plain-English outcomes on every request; request explorer; full-path traces (`hmg-ask`) | done |
| A reusable Terraform module giving new services the same telemetry | future work |

## Using it

Point any OpenAI-compatible client at the base URL with a gateway API key:

```bash
curl https://api.hmg.studioelif.dev/v1/chat/completions \
  -H "Authorization: Bearer $HMG_API_KEY" -H 'Content-Type: application/json' \
  -d '{"model":"hmg-auto","messages":[{"role":"user","content":"Hello"}]}'
```

| Model | Goes to |
|---|---|
| `hmg-auto` | the home model for prompts up to about 2,000 tokens, Bedrock for longer ones, and Bedrock whenever the home node is unhealthy or fails before answering |
| `hmg-home` | the home model only (503 while it's unhealthy) |
| `hmg-bedrock` | Claude Haiku 4.5 on Bedrock only |

Responses carry `X-HMG-Backend`, `X-HMG-Backend-Model` and, when the router
had a reason, `X-HMG-Route`. A throttled request gets 503 with
`Retry-After`.

To see a request's whole path, from this machine to the last word of the
answer, send it with `hmg-ask` (built by `make build`):

```bash
scripts/ask-collector up        # a local collector, using your AWS login
HMG_API_KEY=... bin/hmg-ask "What does a circuit breaker do?"
```

The answer streams to stdout; the timings (DNS, connect, TLS, first byte,
first word, total), the trace ID and a link to the request explorer go to
stderr. `scripts/ask-collector down` stops the collector.

## Configuration

The gateway reads only environment variables, and refuses to start when one
is invalid, naming it.

| Variable | Default | Meaning |
|---|---|---|
| `HMG_ADDR` | `:8080` | Address to listen on |
| `HMG_LOG_LEVEL` | `info` | `trace`, `debug`, `info`, `warn`, `error` or `fatal` |
| `HMG_BEDROCK_MODEL` | `us.anthropic.claude-haiku-4-5-20251001-v1:0` | Bedrock model or inference profile behind `hmg-bedrock` |
| `HMG_OLLAMA_URL` | (none) | Base URL of the home node's Ollama; empty turns the home model off |
| `HMG_OLLAMA_MODEL` | `qwen3-coder:30b` | Ollama model behind `hmg-home` |
| `HMG_ROUTE_MAX_HOME_PROMPT_TOKENS` | `2000` | Largest estimated prompt `hmg-auto` sends home |
| `HMG_HOME_BREAKER_THRESHOLD` | `3` | Failures in a row that open the home breaker ([ADR-0004](docs/adr/0004-circuit-breaker-for-home-node-health.md)) |
| `HMG_HOME_BREAKER_COOLDOWN` | `15s` | How long the breaker stays open before a trial |
| `HMG_HOME_PROBE_INTERVAL` | `5s` | How often the gateway probes the home node |
| `HMG_HOME_FIRST_TOKEN_TIMEOUT` | `90s` | How long a home answer may take to start before it counts as failed |
| `HMG_HOME_STALL_TIMEOUT` | `30s` | How long a started home answer may go without text before it counts as failed |
| `HMG_KEYS_TABLE` | (none) | DynamoDB table of API-key hashes ([ADR-0003](docs/adr/0003-gateway-issued-api-keys-in-dynamodb.md)); empty turns key checks off, with a warning |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | (none) | Where to send traces over OTLP/HTTP; empty records spans without exporting them |
| `OTEL_SERVICE_NAME`, `OTEL_RESOURCE_ATTRIBUTES` | | Standard OpenTelemetry resource settings |

AWS credentials and region come from the standard AWS SDK chain.

## Running and deploying

```bash
make ci            # formatting, vet, all tests with the race detector
make run-pretty    # the gateway on :8080, logs raw then pretty
make infra-check   # Terraform fmt, validate and tests (no AWS access)
```

Deploying, with AWS credentials for the project's account:

1. **One time:** `make infra-bootstrap` (state bucket), then `make infra-init`.
   Put `alert_email = "..."` in `infra/terraform.tfvars` (git-ignored).
2. **Image first:** `scripts/push-image` builds the committed code (it
   refuses a dirty tree) and pushes it to ECR, tagged with the commit.
3. **Then the stack:** `make infra-plan`, read the plan, `make infra-apply`.
   Without `-var image_tag=...` it runs the most recently pushed image, so
   step 2 must come first: applying a change that depends on new gateway
   code with the old image would ship the change without the code.
4. **Home node,** through Systems Manager from the repo root:
   `scripts/ssm-run <node-id> node/home-wireguard.sh`, then
   `node/home-firewall.sh` and `node/home-otel.sh` (each script's header
   gives its arguments).
5. **Keys:** `HMG_KEYS_TABLE=<table> go run ./cmd/hmg-keys issue <owner>`
   prints a key once; `list` and `revoke <id>` manage them.

## Operating

- **Alerts** email the address in `terraform.tfvars`: SLO fast burn, SLO
  slow burn, and home node down. Each emails again when it clears.
- **Dashboard:** CloudWatch → Dashboards → `hybrid-model-gateway`
  (`terraform -chdir=infra output dashboard_url`).
- **Grafana:** `https://grafana.hmg.studioelif.dev` (user `admin`; the
  password is in Secrets Manager as `hybrid-model-gateway/grafana-admin`):
  the live gateway and its whole history in one place (ADR-0014).
  `scripts/grafana-share` prints read-only public links. The **request
  explorer** (login only) searches requests by text and outcome; clicking
  a trace ID shows that request's log lines and its X-Ray trace. Public
  panels use aggregate queries only, since event-level results carry a
  pointer that encodes the account ID (ADR-0015). Dashboards and
  data sources are files in `grafana/`; change them there, then
  `scripts/push-grafana` and apply.
- **What happened:** every main event has `hmg.outcome` and
  `hmg.explanation` (and `hmg.route.home_cause` or `hmg.error.cause` when
  something failed). Only `failed` means a client saw an error;
  `recovered` and `rerouted` are the gateway working around one.
- **Questions:** `scripts/insights` lists and runs the saved Logs Insights
  queries (traffic by route, latency, cost, refusals, errors, breaker).
- **History:** every request's main event since the gateway went live, as
  Parquet in S3 (ADRs 0009 to 0012). `scripts/athena --saved` lists the saved
  queries (savings, cost by route, latency, timeline, failures, refusals,
  what happened, home model speed) and `--saved NAME` runs one; `scripts/athena "SQL"` runs
  any query against the `requests` table. Field names there have
  underscores for dots (`url.path` is `url_path`).
- **Load:** `HMG_API_KEY=... k6 run -e SCENARIO=steady load/chat.js`.
- **Game day:** `aws fis start-experiment --experiment-template-id
  $(terraform -chdir=infra output -raw fis_template_id)` cuts the tunnel for
  five minutes (ADR-0013); run it with
  `HMG_API_KEY=... k6 run -e SCENARIO=gameday load/chat.js`, whose threshold
  is zero failed requests. Expect the home-node-down email and its
  all-clear.
- **Known limit:** the AWS account's Bedrock quota for Claude Haiku 4.5 is
  10 requests a minute, which is also the failover capacity while the home
  node is down.

## Decisions

Editor setup (Zed, Continue, Aider) is in [`docs/editors.md`](docs/editors.md).

Architecture decisions are recorded in [`docs/adr/`](docs/adr/). They say
what was chosen, what was rejected, and what it costs.

## Origin

Built as the final project for CSCI E-90, *Cloud Services, Infrastructure,
and Computing* (Harvard Extension School, Fall 2026). It is original work
done for that course, and it is intended to outlive it.

The repository is public, as the course requires
([ADR-0006](docs/adr/0006-make-the-repository-public-for-submission.md)),
under the [MIT license](LICENSE).

## AI assistance

Design discussion, documentation drafts and code in this repository are
produced with AI assistance (Claude, via Claude Code), as the course's AI
policy permits with acknowledgement. This section is that acknowledgement,
and the course write-up repeats it; individual commits are not marked. I
review and own everything that is merged.

## References and inspiration

[^hybrid-llm]: D. Ding *et al.*, "Hybrid LLM: Cost-efficient and
    quality-aware query routing," in *Proc. ICLR*, 2024.
    <https://arxiv.org/abs/2404.14618>

[^routellm]: I. Ong *et al.*, "RouteLLM: Learning to route LLMs with
    preference data," in *Proc. ICLR*, 2025.
    <https://arxiv.org/abs/2406.18665>

[^frugalgpt]: L. Chen, M. Zaharia, and J. Zou, "FrugalGPT: How to use large
    language models while reducing cost and improving performance," 2023.
    <https://arxiv.org/abs/2305.05176>

[^obs-eng]: C. Majors, L. Fong-Jones, and G. Miranda, with A. Parker,
    *Observability Engineering*, 2nd ed. O'Reilly, 2026.

[^otel-genai]: OpenTelemetry, "Semantic conventions for generative AI
    systems." The conventions moved to their own repository in June 2026
    and remain in *Development* status.
    <https://github.com/open-telemetry/semantic-conventions-genai>

[^sre-workbook]: "Alerting on SLOs," in *The Site Reliability Workbook*,
    ch. 5. <https://sre.google/workbook/alerting-on-slos/>
