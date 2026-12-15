# ADR-0004: Detect home-node failure with a circuit breaker in the gateway, not Route 53 health checks

- **Status:** Accepted (half-open trial amended by ADR-0013)
- **Date:** 2026-11-17
- **Related:** ADR-0005 (the router)

## Context

The home node (a ThinkCentre M710q running Ollama) is reachable only through
a WireGuard tunnel to a relay in the VPC. It has no public endpoint, by
design: the home router is managed by the ISP, the home IP changes, and
nothing at home accepts inbound connections.

Route 53 health checkers probe from the public internet, so they can check
only public endpoints, or else the state of a CloudWatch alarm. DNS failover
switches a whole name, and takes effect only after TTLs expire and clients
drop their cached answers.

Routing is already decided per request inside the gateway (short prompts to
the home model, everything else to Bedrock), and the failure modes that
matter are per request too: the tunnel drops, the model stalls, the queue at
home backs up, or the first token takes too long.

The circuit breaker pattern, popularized by Michael Nygard's *Release
It!*,[^release-it] wraps calls to a remote dependency and stops calling it
after repeated failures, then tests it again before letting traffic
back.[^fowler-cb]

## Decision

The gateway keeps a circuit breaker for the home backend, with the usual
three states:

- **Closed:** requests eligible for the home model go there.
- **Open:** after a threshold of consecutive failures or time-to-first-token
  timeouts, everything goes to Bedrock.
- **Half-open:** after a cool-down, a few trial requests go home; success
  closes the breaker, failure opens it again.

Alongside it, the gateway actively probes Ollama's health endpoint over the
tunnel every few seconds, so the breaker can open before a user request
fails. A request already in flight when the home node fails is retried on
Bedrock if no tokens have been streamed yet.

Breaker state and every transition are recorded on spans and as metrics. A
CloudWatch alarm on time spent open is for visibility only; it does not
drive routing.

## Consequences

- Failover takes seconds and needs no DNS change or client action.
- Each gateway task keeps its own breaker, so tasks can disagree briefly
  after a failure. Acceptable at this scale.
- The thresholds (failure count, timeout, cool-down) need tuning, and the
  game day (unplugging the home node) is how they get tested.
- A request that has already streamed tokens cannot be moved silently; it
  fails, and the client retries.

## Alternatives considered

- **Route 53 health check on the relay's public IP.** Rejected: it would
  check the relay, not the model behind the tunnel.
- **Route 53 health check tied to a CloudWatch alarm, with DNS failover.**
  Rejected: slower (alarm periods, TTLs, client caching), all-or-nothing per
  name, and the gateway would still need its own fallback for requests that
  fail mid-flight.
- **ALB target-group health checks with the home node as an IP target
  through the relay.** Rejected: the ALB can only shift traffic between
  targets, and Bedrock is not a target, so the fallback decision would still
  live in the gateway.

## Outcome (2026-12-12)

Built as decided (B9), and proven live twice: stopping Ollama opened the
breaker and Bedrock answered every request with none failed, and a timed
outage drill on 2026-12-12 tripped the alarm and its email (ADR-0008).

- Defaults: open after 3 consecutive failures, 15 s cool-down, probe every
  5 s (`GET /api/version`), first-token timeout 90 s; all configurable.
- Half-open allows one trial at a time.
- Transitions are log events (`hmg.breaker.transition`), and a metric filter
  turns openings into `HomeBreakerOpens`. The alarm is "opened in each of 3
  consecutive minutes" rather than "time spent open", because while the
  node is down the breaker reopens after every failed trial. It notifies;
  it does not route.

**Amended by ADR-0013** after the FIS game days: the half-open trial is now
the probe's alone (user requests go home only while the breaker is
closed), and every home call is abandoned when the breaker opens or the
answer stalls.

[^release-it]: M. T. Nygard, *Release It! Design and Deploy
    Production-Ready Software*, 2nd ed. Pragmatic Bookshelf, 2018.

[^fowler-cb]: M. Fowler, "CircuitBreaker," 2014.
    <https://martinfowler.com/bliki/CircuitBreaker.html>
