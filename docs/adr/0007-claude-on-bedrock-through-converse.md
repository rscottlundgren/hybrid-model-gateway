# ADR-0007: Call Bedrock through the Converse API, with Claude Haiku 4.5 as the cloud model and Nova Pro as the fallback

- **Status:** Accepted
- **Date:** 2026-12-12
- **Related:** ADR-0005 (the Go router), issue #1 (P2, bundle B3)

## Context

The gateway sends long prompts, and every request while the home node is
down, to a cloud model on Amazon Bedrock. Clients speak the OpenAI
chat-completions API; the gateway has to translate.

Bedrock offers two ways to call a model:

- **InvokeModel**, whose request body is each provider's own format
  (Anthropic's Messages API for Claude, a different shape for Nova).
- **Converse**, one request and response shape for every model that supports
  it, with system prompts, alternating user/assistant turns, inference
  settings, token usage and a stop reason.[^converse]

Converse has rules a client's conversation may break: turns must alternate
between user and assistant, content may not be empty, and the conversation
starts with the user.

What the project's AWS account (`us-east-1`) could actually call, tested with
the Converse API on 2026-12-11 and 2026-12-12:

| Model | Result |
|---|---|
| Claude Haiku 5.5, Claude Sonnet 5.5 | `AccessDeniedException`: "not available for this account" |
| Claude Haiku 4.5 (`us.anthropic.claude-haiku-4-5-20251001-v1:0`) | Answered once, then `ResourceNotFoundException`: Anthropic's use-case details form has not been submitted for the account |
| Nova Pro (`us.amazon.nova-pro-v1:0`) | Works, no form needed |

`get-foundation-model-availability` reported the Claude models as
`AUTHORIZED` with `agreementAvailability: NOT_AVAILABLE` throughout, so the
model list and the availability call do not tell you whether a call will
succeed. Only a call does.

Anthropic models on Bedrock are sold through AWS Marketplace; promotional
credits may or may not cover Marketplace charges.

## Decision

- The Bedrock backend uses the **Converse API** only. It maps OpenAI
  `system`/`developer` messages to Converse's system field, joins consecutive
  messages from the same role, drops empty messages, and refuses a
  conversation that starts with the assistant. Converse stop reasons map to
  OpenAI finish reasons (`max_tokens` → `length`, content filter or guardrail
  → `content_filter`, otherwise `stop`).
- The model is configuration (`HMG_BEDROCK_MODEL`), not code. The default is
  **Claude Haiku 4.5**, through its US cross-region inference profile.
  **Nova Pro** is the fallback while Claude is unavailable to the account, set
  with the same variable.
- Credentials come only from the default AWS chain: `AWS_PROFILE` on a laptop,
  the ECS task role in AWS. When nothing sets a region, the backend uses
  `us-east-1`.
- A Bedrock failure returns `502` with a fixed message; the AWS error, which
  can include account details, is logged and never sent to the client.

## Consequences

- Swapping Claude for Nova (or a newer Claude once the account can call it) is
  one environment variable, demonstrated on camera in bundle B3.
- One translation layer covers every Bedrock model, so the backend has fewer
  edge cases than per-provider InvokeModel bodies would.
- Converse does not expose every provider-specific feature (for example
  Anthropic-only beta parameters). The gateway does not need them yet.
- Joining same-role messages changes the conversation slightly (two user
  messages become one with a blank line between). Clients do not see this.
- Claude depends on a form only the account owner can submit, and on
  Marketplace billing. Until both are settled, Nova Pro carries the cloud
  route.
- Tool calling is not mapped yet; requests that ask for tools are refused.

## Alternatives considered

- **InvokeModel with Anthropic's native request body.** Rejected: it ties the
  backend to one provider's format and makes the Nova fallback a second
  implementation.
- **Bedrock's OpenAI-compatible endpoint.** Rejected for now: the gateway
  would still need to translate for Nova and to read usage consistently, and
  Converse is the documented common surface across model families.
- **The Anthropic API directly** (the author's plan includes API credits).
  Rejected as the primary cloud route because it removes an AWS service from
  an AWS course project; kept as a possible third backend (stretch).
- **Claude Haiku 5.5 or Sonnet 5.5.** Not available to the account.
- **Nova Pro as the default.** It works today, but Claude is the stronger
  coding model; Nova stays the fallback.

## Outcome (2026-12-12)

Built as decided, with Claude Haiku 4.5 available to the account, so Nova
Pro was never needed. One change since: **throttling** (Bedrock's 429) now
returns **503 with `Retry-After`** instead of 502, so clients wait and
retry, and every failure's `error.type` and `error.message` go on the main
event (commit `2dafb55`, ADR-0008). The AWS error text still never reaches
the client. The account's quota for Haiku 4.5 is 10 requests a minute.

[^converse]: AWS, "Carry out a conversation with the Converse API
    operations," *Amazon Bedrock User Guide*.
    <https://docs.aws.amazon.com/bedrock/latest/userguide/conversation-inference.html>
