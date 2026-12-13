# ADR-0015: Explain every request in plain English, computed by the gateway from typed errors

- **Status:** Accepted
- **Date:** 2026-12-13
- **Related:** issue #8; ADR-0008 (the wide events this adds to); ADR-0013 (the game days that showed the need); ADR-0014 (Grafana)

## Context

The gateway's purpose is to make a system that is hard to see into
explainable: why a request went where it did, and what broke when
something broke. After ADR-0008, every request had one wide event with
about forty fields, but reading one still took knowledge of the code. A
request that the home node failed and Bedrock then answered looked, in the
raw fields, much like a failure (`hmg.route.home_error` held a Go error
string such as `dial tcp …: connect: connection refused`), though the
client never saw an error. The game days (ADR-0013) made this obvious:
during an outage most events carry an error somewhere, and only a few
are failures anyone needs to act on.

Error strings are a poor thing to build on. They change between library
versions, they embed addresses, and two strings for the same cause (a
refused connection, a connection that timed out) read differently.

Logs Insights queries that return rows also return `@ptr`, a pointer to
the log event whose base64 encoding includes the AWS account ID. Any
public panel that lists events would publish it.

## Decision

- **Every main event says what happened** in two new fields:
  `hmg.outcome` and `hmg.explanation`.
  - The outcome comes from a closed set: `served`, `rerouted` (answered
    by Bedrock because home was known to be down), `recovered`
    (something failed during the request and the client still got an
    answer), `failed`, `refused` (key, malformed request, unknown model)
    and `client_left`.
  - The explanation is one sentence a person can read without knowing
    the code, with the numbers that matter (time taken, estimated prompt
    tokens) and, when something went wrong, the cause in words.
- **Causes are a small, closed vocabulary**, in `hmg.route.home_cause`
  (why a home call that was retried failed) and `hmg.error.cause` (why
  the error a client got happened): `home_unreachable`,
  `home_model_stopped`, `home_lost`, `home_stalled`, `home_slow_start`,
  `bedrock_capacity`, `bad_request`, `client_left`, `backend_error`.
- **Causes come from error types, never error text** (`errors.Is` and
  `errors.As` on sentinel errors, syscall errors and `net.Error`). The raw
  error string stays in the event for whoever needs it.
- **The gateway computes both when it writes the event**, from that
  event's own fields (`internal/api/explain.go`). Queries, dashboards and
  the history only read them, so the explanation can't disagree with the
  event it's on, and every consumer gets the same wording.
- **Every log line carries the request's trace ID**, so the explanation,
  the request's other log lines and its trace are one lookup apart.
- **Public panels use aggregate (stats) queries only.** Listing
  individual events, with their explanations, is the job of Grafana's
  request explorer, which requires a login.

## Consequences

- A reader can see at a glance whether anything needs attention:
  `recovered` and `rerouted` mean the system healed itself; only `failed`
  means a client saw an error. In the controlled incident (issue #8, E5),
  42 requests ran through an Ollama stop; the events read served, then
  one `recovered` ("the home computer answered, but its model server
  (Ollama) isn't running … The client saw no error"), then 23
  `rerouted`, with the only `failed` events from requests that asked for
  `hmg-home` by name, which the explanation says.
- The same fields flow into the Athena history (four new columns), so a
  saved query (`what-happened`) can summarize an incident by outcome and
  cause.
- Adding a new failure mode means adding a sentinel error, a cause and
  its sentence; an unrecognized error falls back to `backend_error`
  rather than to its raw text. The vocabulary can drift behind the code
  if that step is skipped; a test maps an example error to each cause.
- The wording lives in Go, so changing a sentence is a deploy, and
  events written before a change keep the old wording. Events from
  before 2026-12-13 have no outcome at all.
- The explanation is English only.

## Alternatives considered

- **Explain at query time** (a Logs Insights or SQL `CASE` over the raw
  fields). No deploy to change wording, but the same logic would be
  written once per query language (Logs Insights, Athena, Grafana) and
  would drift; and some facts (which sentinel error occurred) aren't in
  the fields at all.
- **Match error strings** to decide the cause. Simplest to write, but
  breaks silently when a library rewords an error, and depends on
  addresses and ports that appear in the strings.
- **An LLM summarizing the logs.** Flexible wording, but slow, costly per
  request, not reproducible, and it could explain something that didn't
  happen. A fixed vocabulary can be counted, alerted on and tested.
- **Severity levels alone** (warn for recovered, error for failed).
  Cheaper, but says how bad, not what happened, and a person still needs
  the code to read the event.
- **Public event lists** (row queries on a shared dashboard). The most
  direct view, but `@ptr` would publish the account ID.
