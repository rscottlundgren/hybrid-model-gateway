# ADR-0002: Use an ALB, not API Gateway, as the front door

- **Status:** Accepted
- **Date:** 2026-11-17
- **Related:** ADR-0003 (authentication), ADR-0005 (the router)

## Context

Clients (Zed, Continue, Aider, OpenAI SDKs) speak the OpenAI-compatible HTTP
API and expect streamed responses as server-sent events. The home model runs
on a CPU, so a long prompt can take a minute or more before the first token,
and a full response longer still. The gateway runs as an ECS service on
Fargate in private subnets.

What the AWS front doors allow, as of November 2026:

- **API Gateway REST APIs** default to a 29-second integration timeout. It
  can be raised for Regional and private REST APIs, not edge-optimized
  ones.[^rest-quotas] Since November 2025 REST APIs can stream responses,
  with a request timeout of up to 15 minutes, but only for proxy integrations
  (`HTTP_PROXY`, `AWS_PROXY`) and without endpoint caching.[^rest-streaming]
  Reaching a private ECS service from a REST API needs a VPC link backed by a
  Network Load Balancer.
- **API Gateway HTTP APIs** have a 30-second maximum integration timeout that
  cannot be raised.[^http-quotas]
- **Application Load Balancers** have a configurable connection idle timeout
  from 1 to 4,000 seconds (default 60) and stream responses through as they
  arrive.[^alb-attrs]
- API Gateway's built-in API keys and usage plans meter **requests**; AWS
  says not to use them for authentication or authorization.[^usage-plans]
  This gateway needs to meter **tokens** per key (ADR-0003), so it does its
  own accounting either way.

## Decision

An internet-facing Application Load Balancer is the front door. It
terminates HTTPS with an ACM certificate on a Route 53 name and forwards to
the gateway's ECS service. The idle timeout is raised well above the longest
expected request (starting at 600 seconds), and the gateway's own keep-alive
timeout is set higher than the ALB's, as AWS recommends.[^alb-attrs]
Authentication, rate limiting and token budgets are the gateway's job.

## Consequences

- One component instead of two: no VPC link and no NLB in front of the
  service.
- Streaming and long requests work without per-method timeout settings.
- The ALB has a fixed hourly charge whether or not it carries traffic, where
  API Gateway charges per request. For a single user this costs more.
- Nothing in front of the gateway throttles abuse; AWS WAF rate-based rules
  are a stretch goal.
- ALBs were covered in the course (PSET007), so the novelty of the project
  lies elsewhere; the decision is about fit, not novelty.

## Alternatives considered

- **API Gateway REST API with response streaming.** Viable since November
  2025 and cheaper at low volume. Rejected for now because it adds a VPC
  link and an NLB to reach ECS privately, ties streaming to proxy
  integrations, and its keys and usage plans don't help with token budgets.
  Worth revisiting if the gateway moves to Lambda.
- **API Gateway HTTP API.** Rejected: the 30-second ceiling is too short for
  a CPU-bound model.
- **NLB with TLS termination.** Rejected: no HTTP-level routing or health
  checks, and no path to WAF.

## Outcome (2026-12-12)

Built as decided (issue #3, T8): an internet-facing ALB with an ACM
certificate for `api.hmg.studioelif.dev`, HTTP redirected to HTTPS, idle
timeout 600 s and the gateway's idle timeout 620 s. Streamed answers from
the home model running for minutes have passed through it. Until API keys
arrived, the ALB briefly checked a shared token (a listener rule); that was
removed in B10 and the ALB now forwards everything to the gateway.

[^rest-quotas]: AWS, "Quotas for configuring and running a REST API in API
    Gateway."
    <https://docs.aws.amazon.com/apigateway/latest/developerguide/api-gateway-execution-service-limits-table.html>

[^rest-streaming]: AWS, "Amazon API Gateway now supports response streaming
    for REST APIs," Nov. 2025.
    <https://aws.amazon.com/about-aws/whats-new/2025/11/api-gateway-response-streaming-rest-apis>;
    "Stream the integration response for your proxy integrations."
    <https://docs.aws.amazon.com/apigateway/latest/developerguide/response-transfer-mode.html>

[^http-quotas]: AWS, "Quotas for configuring and running an HTTP API in API
    Gateway."
    <https://docs.aws.amazon.com/apigateway/latest/developerguide/http-api-quotas.html>

[^alb-attrs]: AWS, "Edit attributes for your Application Load Balancer."
    <https://docs.aws.amazon.com/elasticloadbalancing/latest/application/edit-load-balancer-attributes.html>

[^usage-plans]: AWS, "Usage plans and API keys for REST APIs in API
    Gateway."
    <https://docs.aws.amazon.com/apigateway/latest/developerguide/api-gateway-api-usage-plans.html>
