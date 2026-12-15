# ADR-0003: Authenticate with gateway-issued API keys stored in DynamoDB, not Cognito

- **Status:** Accepted
- **Date:** 2026-11-17
- **Related:** ADR-0002 (front door)

## Context

The clients are developer tools: Zed, Continue, Aider and anything built on
an OpenAI SDK. They authenticate the way the OpenAI API does, with a static
key sent as `Authorization: Bearer <key>`. They cannot run an interactive
sign-in, and they don't refresh short-lived tokens.

The gateway needs to know who sent each request for two reasons beyond
access control: to attribute cost, and to enforce budgets. Both are counted
in **tokens**, not requests. There is one user today and perhaps a few
later.

AWS says API Gateway API keys should not be used for authentication or
authorization; they identify clients for metering.[^usage-plans]

## Decision

The gateway issues and checks its own API keys:

- A key is 256 bits of random data with a recognizable prefix (`hmg_`), shown
  once when issued.
- DynamoDB stores only a SHA-256 hash of each key, with its owner, creation
  date, token budget and a disabled flag. A fast hash is enough because the
  keys are long and random, not passwords.
- The gateway checks each request against the table, with a short in-memory
  cache, and compares hashes in constant time.
- Each wide event carries the key's ID, never the key.
- A small CLI issues, lists and revokes keys.

## Consequences

- Clients work unchanged: set a base URL and a key.
- Per-key token accounting and budgets are possible, which is what cost
  attribution needs.
- This is authentication code we own, so it needs tests: unknown, revoked
  and over-budget keys, and a timing-safe comparison.
- Rotation is manual (issue a new key, revoke the old one), and there is no
  single sign-on.
- DynamoDB on-demand cost at this volume is negligible.

## Alternatives considered

- **Amazon Cognito user pools.** Rejected: user sign-in flows need a browser,
  and the machine-to-machine client-credentials flow produces short-lived
  tokens that these tools cannot fetch or refresh on their own.
- **API Gateway API keys and usage plans.** Rejected: not meant for
  authentication,[^usage-plans] they count requests rather than tokens, and
  they would tie the design to API Gateway (see ADR-0002).
- **ALB authentication actions (OIDC or Cognito).** Rejected: designed for
  browser sessions, not bearer keys from a CLI.
- **One shared key in Secrets Manager.** Rejected: no per-key attribution,
  and revoking it locks out every client.

## Outcome (2026-12-12)

Built as decided (B10), with two differences:

- **No token budgets yet.** A record holds the hash, a public ID, the owner,
  the creation time and a disabled flag (`internal/keys/keys.go`). Budgets
  were deferred; the main event carries the key ID and token counts, so
  usage per key is already queryable (`requests-by-api-key`).
- **Revocation takes up to a minute**, the cache lifetime for known keys
  (unknown keys are cached for 10 s). Proven live: a revoked demo key was
  refused 62 s later.

Missing, malformed, unknown and revoked keys get an OpenAI-style 401; a
failure to read the table gets 503, because the key may be fine.

[^usage-plans]: AWS, "Usage plans and API keys for REST APIs in API
    Gateway."
    <https://docs.aws.amazon.com/apigateway/latest/developerguide/api-gateway-api-usage-plans.html>
