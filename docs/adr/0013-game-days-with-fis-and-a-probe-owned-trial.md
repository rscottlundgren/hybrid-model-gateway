# ADR-0013: Test failover with FIS game days, and leave the breaker's half-open trial to the probe

- **Status:** Accepted
- **Date:** 2026-12-12
- **Related:** issue #6; amends ADR-0004 (the circuit breaker); ADR-0008 (the alerts the game day watches)

## Context

ADR-0004's breaker had been tested by stopping Ollama by hand: the model
fails fast (connection refused), the breaker opens, Bedrock answers. That
is the easy failure. The harder one is the network itself dying: when the
WireGuard relay stops, packets to the home node vanish without an error,
so nothing fails fast.

AWS Fault Injection Service (FIS) runs such failures as repeatable
experiments from a template, with stop conditions (CloudWatch alarms that
end the experiment early) and a log of what happened.[^fis]

The first game day (2026-12-12, 19:15 ET) stopped the relay for five
minutes under gentle traffic (6 requests a minute, `load/chat.js`
`SCENARIO=gameday`) and found two flaws:

1. A request already being answered at home when the relay stopped hung
   until the client gave up at 120 s. Non-streamed home calls had a
   connect timeout but no deadline after that. It was also logged as 200.
2. During the outage every other request took about 5.5 s instead of
   0.5 s. When the breaker's cool-down ended, the half-open trial went to
   whichever call came first, often a user request, which then waited
   out the 5 s connect timeout before Bedrock answered it.

## Decision

- **Failover is tested with an FIS game day:** a Terraform-managed
  template (`infra/fis.tf`) stops the relay for five minutes and starts it
  again, with the SLO fast-burn alert as its stop condition. It runs with
  gentle traffic whose threshold is zero failed requests.
- **Only the probe runs the half-open trial.** User requests go home only
  while the breaker is closed. This amends ADR-0004, whose half-open state
  let "a few trial requests go home".
- **Every home call is watched:** first text within 90 s, then no gap over
  30 s (`HMG_HOME_STALL_TIMEOUT`), and the call is abandoned the moment the
  breaker opens. Non-streamed home calls are streamed from Ollama inside
  the gateway so progress is visible, and an abandoned call is retried on
  Bedrock when the client hasn't received anything.
- A client that leaves before anything is written is logged as 499.

## Consequences

- Game day #2 (19:54 ET, after commit `dfe60c8`) passed: 0 of 96 requests
  failed, p95 1.13 s (was 5.55 s). The request in flight when the relay
  stopped was rescued at 15.7 s, when the probe opened the breaker; the 31
  requests during the outage went straight to Bedrock in about 0.47 s.
- Recovery depends on the probe: the breaker closes within one probe
  interval (5 s) plus the cool-down (15 s) of the node coming back,
  whatever the traffic. The game days saw home answering again within
  about 3 s (#1) and 14 s (#2) of the relay being seen running.
- A call can be abandoned while healthy if the breaker opens for another
  reason (three probe failures in a row). The probe checks only that
  Ollama answers, so that means the node really is unreachable.
- Each run costs about $0.50 (FIS charges per action-minute) and emails
  the home-node-down alert and its all-clear. Traffic must stay under the
  Bedrock quota (10 requests a minute), or throttling, not the fault,
  trips the stop condition.
- 499s stay out of the SLO: clients also cancel on purpose.

## Alternatives considered

- **Stopping Ollama by hand.** Already done; it tests the fail-fast path
  only, and isn't repeatable or logged.
- **Network disruption actions on the subnet** (`aws:network:disrupt-
  connectivity`). The relay shares a public subnet with the load balancer,
  so this would cut the front door too.
- **Keeping user requests as half-open trials** with a shorter connect
  timeout. Still makes some users wait, and a short timeout misreads a
  slow but healthy node as down. The probe already exists to do this.
- **A single overall deadline for home calls.** Long answers from a CPU
  model legitimately take minutes; a first-token and stall deadline catch
  a dead connection without cutting off a slow but healthy answer.

[^fis]: AWS, "What is AWS Fault Injection Service?" https://docs.aws.amazon.com/fis/latest/userguide/what-is.html
