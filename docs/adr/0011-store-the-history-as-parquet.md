# ADR-0011: Store the request history as Parquet, converted by Firehose against a Glue schema

- **Status:** Accepted
- **Date:** 2026-12-12
- **Related:** issue #5; ADR-0009; ADR-0010; ADR-0012

## Context

Athena charges by the data each query scans, and most questions about the
gateway read a few fields of many requests (backend, route, tokens,
duration). Firehose can write the JSON events as they are, or convert them
to a columnar format, Apache Parquet or ORC, against a schema held in the
Glue Data Catalog.[^conversion] Conversion is strict: a record that doesn't
fit the schema is written to an error prefix instead of the table.

## Decision

Firehose converts each event to Parquet (Snappy compression) using the
schema of the `requests` table in Glue, and writes the files to the history
bucket. The Glue table is defined in Terraform from the main event's fields.

## Consequences

- A query reads only the columns it names, so scans (and Athena's bill)
  stay small; files are a fraction of the JSON's size.
- The schema must be maintained: a new field on the main event is ignored
  until a column is added, and a field whose type changes is rejected to the
  error prefix. Rejections are visible, not silent.
- Conversion adds a small per-GB charge to Firehose.
- The 30-day CloudWatch retention no longer limits history questions.

## Alternatives considered

- **Gzipped JSON in S3.** No schema to maintain and nothing rejected, but
  every query scans every byte of every event.
- **ORC.** Also columnar and supported; Parquet is the more common choice
  across tools (Athena, Spark, DuckDB), which matters if the data is read
  elsewhere later.
- **Keeping everything in CloudWatch** with longer retention. Logs Insights
  queries are limited in time range, rows and concurrency, and storage there
  costs more than S3.

## Outcome (2026-12-12)

Built as decided (A2), with Snappy compression. The table's 45 columns were
taken from every field that had appeared on a main event and checked against
the field names in the code. Queries over the whole history scan 3 to 15 KB
each (A4). The only records rejected so far are CloudWatch's empty control
messages (ADR-0009, Outcome); no real event has failed conversion.

[^conversion]: AWS, "Convert input data format in Amazon Data Firehose." https://docs.aws.amazon.com/firehose/latest/dev/record-format-conversion.html
