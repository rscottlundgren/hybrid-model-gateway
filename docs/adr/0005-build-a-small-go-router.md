# ADR-0005: Build a small Go router rather than adopt LiteLLM or Agent Router

- **Status:** Proposed
- **Date:** 2026-11-17
- **Related:** ADR-0002, ADR-0003, ADR-0004

## Context

Open-source AI gateways already exist that route between model providers,
fall back on failure and emit telemetry:

- **LiteLLM**, a Python proxy with an OpenAI-compatible API, whose router
  advertises load balancing, health checks and fallback chains.[^litellm]
- **Agent Router**, formerly Envoy AI Gateway, built on Envoy Proxy and Envoy
  Gateway. It was renamed and moved to the Agentic AI Foundation in September
  2026.[^agent-router] Envoy Gateway is configured through Kubernetes
  resources.

This project runs on ECS, not Kubernetes. Its value lies in the routing
policy, the failure handling and the telemetry design, and the course
requires original work with any borrowed code cited.[^syllabus] The author
prefers Go to Python.

## Decision

Write a small Go service that:

- serves the OpenAI-compatible endpoints the clients use:
  `/v1/chat/completions`, `/v1/completions` (fill-in-the-middle for
  autocomplete) and `/v1/models`, with streaming passed through;
- forwards home-bound requests to Ollama's OpenAI-compatible API and
  translates Bedrock-bound requests to the Bedrock Converse API;
- implements the routing policy, the circuit breaker (ADR-0004) and the API
  keys (ADR-0003);
- is instrumented with OpenTelemetry from the start.

Out of scope: other providers, response caching, prompt management and a
user interface.

## Consequences

- The routing and telemetry design is code that can be read, tested and
  explained, not configuration of someone else's product.
- More to own: request translation has edge cases (tool calls, streaming
  chunk formats, error shapes), and they need tests.
- The gateway keeps the OpenAI-compatible interface, so clients don't care
  what implements it; replacing it with an existing gateway later is
  possible.
- It will lack features the mature gateways have. That is acceptable for one
  user and two backends.

## Alternatives considered

- **LiteLLM.** Fastest to stand up. Rejected: the interesting parts would be
  configuration rather than original work, it is Python, and gaps in its
  open-source fallback and clustering features are debated.[^litellm]
- **Agent Router (formerly Envoy AI Gateway).** Rejected: designed around
  Kubernetes and Envoy Gateway, which this ECS-based design does not run.
  Worth revisiting if the platform moves to EKS.
- **No router: Bedrock only, or the home model only.** Rejected: routing
  between them is the point of the project.

[^litellm]: LiteLLM, "What is an AI gateway?"
    <https://www.litellm.ai/blog/what-is-an-ai-gateway>

[^agent-router]: Agentic AI Foundation, "Envoy AI Gateway is now Agent
    Router and is joining the Agentic AI Foundation," Sept. 2026.
    <https://aaif.io/blog/agent-router-joins-aaif>

[^syllabus]: CSCI E-90 syllabus, Fall 2026, "Writing Code."
