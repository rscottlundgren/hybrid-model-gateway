# Using the gateway from editors

The gateway speaks the OpenAI chat completions API, so editors that accept
a custom OpenAI-compatible endpoint can use it. You need a gateway API key
(`hmg_...`, issued with `hmg-keys`); keep it in a password manager or the
editor's keychain, never in a settings file in git.

| Model | Use it for |
|---|---|
| `hmg-auto` | everyday chat: short prompts are answered at home, long ones by Bedrock |
| `hmg-home` | forcing the home model (4,096-token context; slow on long prompts) |
| `hmg-bedrock` | forcing Claude Haiku 4.5 |

**What works:** chat, inline edits, and Aider's edit loop.
**What doesn't, yet:**

- **Tool calling.** The gateway calls no tools. Tools a client offers are
  ignored and the model answers in text, which is what OpenAI's API allows
  when `tool_choice` is `auto` (the default). So agent panels work for
  questions and explanations, but can't read or edit files through tools.
  A request that *requires* a tool call (`tool_choice: "required"` or a
  named function) gets a 400. Zed 1.31's agent panel sends tools even when
  the model's settings say it has none.
- **Autocomplete / edit prediction.** It needs `/v1/completions`
  (fill-in-the-middle), which the gateway doesn't serve (ADR-0005, Outcome).
- **Heavy Bedrock use.** The AWS account allows 10 Bedrock requests a
  minute; past that, requests get 503 with `Retry-After`.

## Zed

In `~/.config/zed/settings.json`:

```jsonc
"language_models": {
  "openai_compatible": {
    "hmg": {
      "api_url": "https://api.hmg.studioelif.dev/v1",
      "available_models": [
        { "name": "hmg-auto", "display_name": "HMG auto (home or Bedrock)",
          "max_tokens": 200000, "max_output_tokens": 8192,
          "capabilities": { "tools": false, "images": false, "parallel_tool_calls": false, "prompt_cache_key": false } },
        { "name": "hmg-home", "display_name": "HMG home (Qwen3-Coder 30B)",
          "max_tokens": 4096, "max_output_tokens": 2048,
          "capabilities": { "tools": false, "images": false, "parallel_tool_calls": false, "prompt_cache_key": false } },
        { "name": "hmg-bedrock", "display_name": "HMG Bedrock (Claude Haiku 4.5)",
          "max_tokens": 200000, "max_output_tokens": 8192,
          "capabilities": { "tools": false, "images": false, "parallel_tool_calls": false, "prompt_cache_key": false } }
      ]
    }
  }
}
```

The key: open the agent settings (`agent: open settings`), find the `hmg`
provider and paste the key; Zed keeps it in the system keychain. (Or set
`HMG_API_KEY` in the environment Zed starts from.) Pick an HMG model in the
agent panel or inline assist (`ctrl-enter`).

## Continue (VS Code, JetBrains)

In `~/.continue/config.yaml`:

```yaml
name: hybrid-model-gateway
version: 0.0.1
schema: v1

models:
  - name: HMG auto
    provider: openai
    model: hmg-auto
    apiBase: https://api.hmg.studioelif.dev/v1
    apiKey: ${{ secrets.HMG_API_KEY }}
    roles: [chat, edit, apply]
  - name: HMG home
    provider: openai
    model: hmg-home
    apiBase: https://api.hmg.studioelif.dev/v1
    apiKey: ${{ secrets.HMG_API_KEY }}
    roles: [chat, edit]
```

Put the key in `~/.continue/.env` as `HMG_API_KEY=hmg_...` (not in git).
That file holds the key in plain text: Continue reads it as data and can't
call a password manager. Keep it private (`chmod 600`), and revoke the key
when you stop using the gateway. 1Password's Environments feature can serve
such a file from the vault without writing it to disk, where available;
launching the editor through `op run` is the other way to keep the key out
of files.
No `autocomplete` role, and no `tool_use` capability, for the reasons above.

## Aider

```bash
export OPENAI_API_BASE=https://api.hmg.studioelif.dev/v1
export OPENAI_API_KEY=$(op read "op://<vault>/<item>/<field>")   # or your own secret store
aider --model openai/hmg-auto --no-show-model-warnings
```

`openai/` tells Aider to use the OpenAI-compatible client with the base URL;
`--no-show-model-warnings` silences its notice that it doesn't know the
model's context size. Aider sends a repository map with each request, which
usually makes prompts long enough to go to Bedrock.
