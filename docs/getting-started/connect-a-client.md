---
title: Connect Claude Code and Codex
order: 10
icon: mdi:connection
---

You need `aigw` on your machine, and from your admin the address of the gateway, the issuer and the client ID.

## Sign in

```bash
aigw login --issuer https://login.example.com --client-id <client-id>
aigw token > /dev/null && echo "signed in"
```

The session stays in the keychain of your operating system.
`aigw token` renews it when needed, so you sign in again only when your company ends the session.

## Claude Code

Add this to `~/.claude/settings.json`, with the absolute path of `aigw`:

```json
{
  "apiKeyHelper": "/path/to/aigw token",
  "env": {
    "ANTHROPIC_BASE_URL": "https://ai.example.com",
    "CLAUDE_CODE_API_KEY_HELPER_TTL_MS": "50000"
  }
}
```

## Codex

Add this to `~/.codex/config.toml`.
Codex ignores these settings in the `.codex` directory of a project.

```toml
model = "gpt-6.1-sol"
model_provider = "aigw"

[model_providers.aigw]
name = "ai-gateway"
base_url = "https://ai.example.com/v1"
wire_api = "responses"

[model_providers.aigw.auth]
command = "/path/to/aigw"
args = ["token"]
refresh_interval_ms = 50000
```

## Other programs

Any SDK for the Anthropic or OpenAI API works.
Set its base URL to the gateway, and pass the output of `aigw token` as the key.
`GET /v1/models` lists what you may use.

## If a request is refused

| Status | Meaning | Do this |
|---|---|---|
| 401 | The token is missing or expired | Run `aigw login` |
| 403 | Your groups don't include this model, a rule refused the request, or no provider can prove zero data retention | Read the message, it says which one |
| 429 | Your budget is used up, or every provider is at its limit | The message says when the budget resets |

Give your admin the `X-Aigw-Request-Id` of the answer if the message doesn't help.
