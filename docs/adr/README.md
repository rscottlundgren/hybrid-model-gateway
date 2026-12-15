# Architecture Decision Records

Short documents recording decisions that were **chosen**, not merely
implemented: what the situation was, what we picked, what we rejected, and
what it costs.

## What goes where

| Where       | Answers                                          |
| ----------- | ------------------------------------------------ |
| `README.md` | what this is                                     |
| `docs/adr/` | why we chose it, what we rejected, what it costs |

`README.md` **links** to ADRs rather than restating their reasoning. A
rationale paragraph that appears in two places will eventually disagree with
itself.

## Conventions

- Filename: `NNNN-kebab-case-title.md`, numbered in the order decided.
- Never edit an accepted ADR's Decision. To change course, write a new ADR and
  set the old one's status to `Superseded by ADR-NNNN`.
- Status is one of `Proposed`, `Accepted`, `Superseded by ADR-NNNN`,
  `Deprecated`. Technical decisions stay `Proposed` until the build confirms
  them.
- Sources are cited as GitHub footnotes (`[^name]`) at the foot of each ADR.
- Start from [`0000-template.md`](0000-template.md).

## Index

| ADR | Title | Status |
| --- | --- | --- |
| [0001](0001-keep-the-gateway-in-its-own-repository.md) | Keep the gateway in its own repository, private until graded | Superseded by 0006 |
| [0002](0002-alb-rather-than-api-gateway.md) | Use an ALB, not API Gateway, as the front door | Accepted |
| [0003](0003-gateway-issued-api-keys-in-dynamodb.md) | Authenticate with gateway-issued API keys stored in DynamoDB, not Cognito | Accepted |
| [0004](0004-circuit-breaker-for-home-node-health.md) | Detect home-node failure with a circuit breaker in the gateway, not Route 53 health checks | Accepted |
| [0005](0005-build-a-small-go-router.md) | Build a small Go router rather than adopt LiteLLM or Agent Router | Accepted |
| [0006](0006-make-the-repository-public-for-submission.md) | Make the repository public for submission, under the MIT license | Accepted |
| [0007](0007-claude-on-bedrock-through-converse.md) | Call Bedrock through the Converse API, with Claude Haiku 4.5 as the cloud model and Nova Pro as the fallback | Accepted |
| [0008](0008-observability-wide-events-slo-and-two-collectors.md) | Observe through wide events, alert on an SLO's burn rate, and trace through sampling collectors | Accepted |
| [0009](0009-firehose-decompresses-cloudwatch-logs-no-lambda.md) | Feed the request history through Firehose's built-in CloudWatch Logs processing, not a Lambda | Accepted |
| [0010](0010-dotted-field-names-become-underscores.md) | Turn dots in field names into underscores in the history tables | Accepted |
| [0011](0011-store-the-history-as-parquet.md) | Store the request history as Parquet, converted by Firehose against a Glue schema | Accepted |
| [0012](0012-partition-projection-not-crawlers.md) | Find the history's partitions with Athena partition projection, not a Glue crawler | Accepted |
| [0013](0013-game-days-with-fis-and-a-probe-owned-trial.md) | Test failover with FIS game days, and leave the breaker's half-open trial to the probe | Accepted |
| [0014](0014-self-hosted-grafana-on-fargate.md) | Self-host Grafana on the gateway's Fargate cluster, configured as code | Accepted |
| [0015](0015-plain-english-outcomes-computed-at-the-source.md) | Explain every request in plain English, computed by the gateway from typed errors | Accepted |
| [0016](0016-trace-the-full-path-from-the-client.md) | Trace a request's full path with a small client that starts the trace | Accepted |
