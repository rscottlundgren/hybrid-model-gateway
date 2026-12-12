# ADR-0012: Find the history's partitions with Athena partition projection, not a Glue crawler

- **Status:** Accepted
- **Date:** 2026-12-12
- **Related:** issue #5; ADR-0011

## Context

Firehose writes files under a time-based prefix, one folder per day here.
Athena can skip days outside a query's range, which keeps scans small, but
only if the table knows which partitions exist. The usual ways to tell it
are a Glue crawler that scans S3 on a schedule, or adding each partition by
hand (`ALTER TABLE ADD PARTITION`, `MSCK REPAIR TABLE`). Partition
projection instead describes the partition layout in the table's
properties, and Athena computes the partitions at query time.[^projection]

## Decision

The `requests` table is partitioned by day (`dt`), and uses partition
projection: a date range starting when the gateway went live, a daily
interval, and a storage template matching the prefix Firehose writes. No
crawler, no partition maintenance.

## Consequences

- New days are queryable as soon as Firehose writes them, with nothing to
  run or schedule.
- One less moving part and no crawler charges.
- The projection must match Firehose's prefix exactly; a mismatch shows as
  queries that return nothing. The prefix and the template are set next to
  each other in Terraform for that reason.
- Partition projection is an Athena feature: other engines reading the same
  Glue table (Spark, for instance) don't see the projected partitions.

## Alternatives considered

- **A Glue crawler.** Discovers partitions and can infer schema, but runs on
  a schedule (so new days lag), costs per run, and may change the schema on
  its own, which conflicts with the fixed schema of ADR-0011.
- **Adding partitions by hand or with `MSCK REPAIR TABLE`.** Works, but
  someone or something has to remember to run it every day.
- **No partitions.** Simplest, but every query scans the whole history.

## Outcome (2026-12-12)

Built as decided (A1): `dt` projected daily from 2026-12-12, with the
prefix Firehose writes and the template Athena reads defined side by side.
New days are queryable as soon as they land. One clarification the build
made explicit: **`dt` is the day Firehose delivered an event**, not the day
it happened. For live traffic they match; the backfilled events all sit in
the backfill's day. Questions about when something happened use the
`timestamp` column.

[^projection]: AWS, "Use partition projection with Amazon Athena." https://docs.aws.amazon.com/athena/latest/ug/partition-projection.html
