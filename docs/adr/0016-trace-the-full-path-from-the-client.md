# ADR-0016: Trace a request's full path with a small client that starts the trace

- **Status:** Accepted
- **Date:** 2026-12-13
- **Related:** issue #8; ADR-0008 (the gateway's tracing and sampling); ADR-0015 (trace IDs on every log line)

## Context

The gateway's traces (ADR-0008) start when a request reaches it, after
DNS, connecting, TLS and the trip across the internet. From the person
typing a prompt, the time that matters is from sending to the last word
of the answer, and part of it is spent before the gateway sees anything.

W3C Trace Context lets a client start a trace and pass it on in a
`traceparent` header; the gateway already extracts it. Editors (Zed,
Continue, Aider) don't send one, and can't be made to. Go's `httptrace`
reports when each step of an outgoing request happens. The gateway's
collector keeps 20% of ordinary traces (ADR-0008), so a given request's
trace may not exist.

## Decision

- **`hmg-ask` (`cmd/hmg-ask`)** sends one prompt to the gateway, streams
  the answer, and starts the trace on the laptop: a root span for the
  whole request and child spans for DNS lookup, connecting, the TLS
  handshake, sending, waiting for the first byte and receiving the
  answer, timed by `httptrace`. It passes the trace on in `traceparent`
  and identifies itself as `hmg-ask/1`.
- **The gateway adds its own steps as spans** under the same trace: the
  API key check, the routing decision, the model call and streaming the
  answer to the client. Its server span records the client's user agent.
- **Its spans go to a collector on the laptop** (`scripts/ask-collector`,
  the ADOT collector in Docker on `localhost:4318`), which sends them to
  X-Ray with short-lived credentials from the user's own AWS login.
- **The gateway's collector always keeps `hmg-ask` traces**, by a tail
  sampling policy on the user agent, ahead of the 20% sample.
- `hmg-ask` prints the timings, the trace ID, and a link to that request
  in Grafana's request explorer.

## Consequences

- One trace shows the whole path. The first one (trace
  `1-2e5e92de-932f356da7e0ed324b047c2e`) took 3,525 ms: DNS 42 ms,
  connecting 24 ms, TLS 39 ms, the first byte at 778 ms, then 2,639 ms
  receiving; inside the gateway, the key check took 55 ms, routing under
  a millisecond and the model call 3,341 ms.
- Editors' requests are still traced from the gateway on; only requests
  made with `hmg-ask` (or another client that sends `traceparent`) have
  the client's part.
- Running the local collector needs Docker and a current AWS login. The
  credentials are passed to the container as environment variables, so
  they are visible to `docker inspect` on the laptop until the container
  is removed; they expire with the login session.
- Anyone who sets the `hmg-ask` user agent is always sampled. With keys
  required and traffic this small, that costs nothing that matters.
- The client's clock and AWS's are different machines' clocks; spans
  from the two sides can be offset by a few milliseconds.

## Alternatives considered

- **Instrument an editor.** The real client, but none of the three
  offers a way to send `traceparent`, and patching one is out of scope.
- **Time the request with `curl -w`.** Gives the same phase timings, but
  as text, not as spans in the same trace as the gateway's.
- **Send spans straight to X-Ray from the client.** No collector to run,
  but the client would need AWS signing and the X-Ray exporter; OTLP to
  a local collector keeps the client standard OpenTelemetry.
- **Raise the gateway's sampling to 100%.** Every trace kept, at a cost
  that grows with traffic, to guarantee one kind of request; a policy on
  the user agent keeps exactly the traces that were asked for.
