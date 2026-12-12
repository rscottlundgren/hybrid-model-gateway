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
  model and long-context requests, a busy home queue, or an unhealthy home
  node to Amazon Bedrock. This is the hybrid, cost-aware routing pattern
  studied in [^hybrid-llm], [^routellm] and [^frugalgpt]; learned routing is
  future work.
- **Observe everything.** OpenTelemetry wide events [^obs-eng] following the
  GenAI semantic conventions [^otel-genai], tail sampling, prompt text kept
  out of traces, cost derived at query time, and an SLO with multiwindow,
  multi-burn-rate alerts [^sre-workbook]. Telemetry goes to three backends:
  X-Ray and CloudWatch, self-hosted Grafana and Tempo, and Parquet in S3
  queried with Athena.
- **Package it as a platform.** A reusable Terraform module gives any new
  service the same telemetry by default.

The OpenTelemetry GenAI conventions are still marked *Development*, not
stable [^otel-genai]. This project pins the version it follows.

## Status

| Area | State |
|---|---|
| Design and ADRs | in progress |
| Gateway (Go) | not started |
| Home node (Ansible, WireGuard, Ollama) | not started |
| Infrastructure (Terraform) | not started |
| Telemetry pipeline | not started |

## Decisions

Architecture decisions are recorded in [`docs/adr/`](docs/adr/). They say
what was chosen, what was rejected, and what it costs.

## Origin

Built as the final project for CSCI E-90, *Cloud Services, Infrastructure,
and Computing* (Harvard Extension School, Fall 2026). It is original work
done for that course, and it is intended to outlive it.

The repository is private until the course is graded, then public (see
[ADR-0001](docs/adr/0001-keep-the-gateway-in-its-own-repository.md)).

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
