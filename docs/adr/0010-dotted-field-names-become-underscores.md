# ADR-0010: Turn dots in field names into underscores in the history tables

- **Status:** Accepted
- **Date:** 2026-12-12
- **Related:** issue #5; ADR-0008; ADR-0011

## Context

The wide events follow OpenTelemetry's naming, which uses dots inside flat
keys: `url.path`, `hmg.backend`, `gen_ai.usage.input_tokens`. In SQL, Glue
and Parquet, a dot means a field inside a nested structure, so `url.path`
would be read as the `path` member of a `url` column. Column names with dots
are rejected or misread along the way.

Firehose's JSON reader (the OpenX JSON SerDe) has an option to convert dots
in JSON keys to underscores as it reads each record.[^openx]

## Decision

The history tables use the event's field names with every dot replaced by
an underscore (`url.path` becomes `url_path`). Firehose does the renaming
while converting to Parquet; the gateway's events are unchanged.

## Consequences

- Every field is queryable in Athena without quoting tricks or nested types.
- Names differ between CloudWatch (dots) and Athena (underscores). The rule
  is mechanical, so a query moves between them by substitution.
- Two keys that differ only by dot versus underscore would collide. None do
  today; a test or review should keep it that way.

## Alternatives considered

- **Nested structs** (`url STRUCT<path: STRING>`). Faithful to the dotted
  names, but the events are flat JSON, so this needs a transform to build
  the nesting, and queries get longer.
- **Explicit column-to-key mappings** for every field. Works, but each new
  field needs a mapping as well as a column; the blanket rule needs neither.
- **Renaming fields in the gateway.** Would break the OpenTelemetry
  conventions the events deliberately follow (ADR-0008).

## Outcome (2026-12-12)

Built as decided (A2): one setting on Firehose's JSON reader
(`convert_dots_in_json_keys_to_underscores`). The fields queried back in
Athena (paths, status, model, backend, route, tokens, key owner, timings,
Ollama speeds, error type) all landed in their columns; `url.path` is
`url_path`, and so on. No key collides with another after
the change.

[^openx]: AWS, "OpenXJsonSerDe" (Amazon Data Firehose API Reference), `ConvertDotsInJsonKeysToUnderscores`. https://docs.aws.amazon.com/firehose/latest/APIReference/API_OpenXJsonSerDe.html
