---
title: Connect Claude Code and Codex
order: 10
icon: mdi:connection
---

You need `aigw` on your machine and the address of the gateway.
Two commands do the rest.

## Sign in and set up

```bash
aigw login https://ai.example.com
aigw setup
```

`aigw login` asks the gateway where to sign in, opens your browser, and keeps the session in the keychain of your operating system.
`aigw token` renews it when needed, so you sign in again only when your company ends the session.

`aigw setup` writes the gateway into `~/.claude/settings.json` and `~/.codex/config.toml`.
It changes only its own entries and keeps each file as it was beside it, with the ending `.bak`.
`aigw setup --print` shows what it would write and changes nothing.
`aigw setup codex` sets up one program only.
`aigw setup --remove` takes the gateway out of the files again and leaves everything else in them.

Start the program again and type `/model`.
The list comes from the gateway each time, so nothing on your machine changes when your admin adds a model or your groups change.

If the gateway doesn't say where to sign in, pass it yourself:

```bash
aigw login --issuer https://login.example.com --client-id <client-id>
aigw setup --gateway https://ai.example.com
```

The web UI has the same steps with your gateway's address filled in, on its **Connect** page.
Its **Models** page shows every model, what it costs, where it runs, and whether you may use it.

## What setup writes

You can also make these entries by hand.

### Claude Code

`~/.claude/settings.json`, with the absolute path of `aigw`:

```json
{
  "apiKeyHelper": "/path/to/aigw token",
  "env": {
    "ANTHROPIC_BASE_URL": "https://ai.example.com",
    "CLAUDE_CODE_API_KEY_HELPER_TTL_MS": "50000",
    "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1"
  }
}
```

With the last line, Claude Code asks the gateway for its models at every start.
It keeps only names that contain `claude` or `anthropic`.
For the other models you may use, `aigw setup` adds a row each to `modelPicker.options` in the same file.
Run it again when you want a new one of those in the picker, or pass `--other-models=false` to leave them out.
`aigw setup` remembers the rows it wrote, so a later run removes the row of a model that is gone and never touches a row of your own.

### Codex

`~/.codex/config.toml`.
Codex ignores these settings in the `.codex` directory of a project.

```toml
model_provider = "aigw"

[model_providers.aigw]
name = "AI gateway"
base_url = "https://ai.example.com/v1"
wire_api = "responses"

[model_providers.aigw.auth]
command = "/path/to/aigw"
args = ["token"]
refresh_interval_ms = 50000
```

Codex reads every model from the gateway and starts with the one your admin made its default, so the file names no model.
It only asks a gateway whose address starts with `https`.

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
