# ADR-0009: Feed the request history through Firehose's built-in CloudWatch Logs processing, not a Lambda

- **Status:** Accepted
- **Date:** 2026-12-12
- **Related:** issue #5; ADR-0008 (wide events); ADR-0010, ADR-0011, ADR-0012

## Context

Each request's main event is a JSON line in CloudWatch Logs, kept 30 days.
To query the whole history with SQL (issue #5), the events must reach S3.
A CloudWatch Logs subscription filter can stream a log group to Kinesis Data
Firehose, but it does not send events one by one: it sends gzip-compressed
batches, each an envelope (log group, stream, a list of events, and
occasional control messages). Something must unpack them before the events
can be stored or converted.

Firehose can now do that itself: a decompression processor for CloudWatch
Logs and a message-extraction option that keeps only each event's message
text.[^cwl-decompress]

## Decision

The gateway's log group has one subscription filter, which sends the main
events to a Firehose stream. The stream unpacks them with its built-in
CloudWatch Logs decompression and message extraction, then hands the JSON
events to record format conversion (ADR-0011). There is no Lambda function
in the pipeline.

## Consequences

- No code to write, test, deploy, permission or monitor for the
  transformation: it is configuration in Terraform.
- The pipeline is only as flexible as Firehose's processors. Filtering or
  reshaping events beyond extraction would need a Lambda after all, or
  happen at query time in Athena.
- Delivery to S3 is near real time but batched: events appear after the
  buffering interval (minutes), not instantly. CloudWatch stays the place for
  live questions.
- Firehose charges per GB ingested plus a conversion charge; at this
  gateway's volume (a few MB a day) the cost is cents a month.

## Alternatives considered

- **A Lambda transform.** The long-standing pattern, and fully flexible, but
  it adds a function, its role, its logs and its failure modes for work
  Firehose now does natively.
- **Scheduled exports from CloudWatch Logs to S3** (`CreateExportTask`).
  No streaming, one export at a time per account, and the output is gzip
  text, not Parquet: queries would scan everything.
- **Writing to S3 from the gateway.** Couples request handling to a second
  sink and duplicates what the logs already carry; the wide event stays the
  single source of truth.

## Outcome (2026-12-12)

Built as decided (issue #5, A2). The stream unpacks CloudWatch's batches
and extracts each event with no function in the path; rows reach Athena
about a minute after the request. Two things the build found:

- **Such a stream accepts records only from CloudWatch.** A direct
  `PutRecordBatch` is refused ("not originating from CloudWatch"). The
  backfill (A3) therefore replays old events through a temporary log group
  subscribed to the same stream, not the gateway's own group, whose metric
  filters would count them twice and could fire the SLO alarms.
- **CloudWatch sends an empty control message** when a subscription is
  created or changed. Extraction leaves nothing of it, so Parquet conversion
  rejects it to `errors/`: three so far, all harmless.

The subscription also leaves out `/healthz`: the load balancer's checks were
thousands of rows a day that answer no question.

[^cwl-decompress]: AWS, "Decompress CloudWatch Logs" (Amazon Data Firehose Developer Guide). https://docs.aws.amazon.com/firehose/latest/dev/writing-with-cloudwatch-logs-decompression.html
