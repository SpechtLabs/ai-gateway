---
title: Connect Claude Code and Codex
order: 10
icon: mdi:connection
---

This tutorial connects Claude Code and Codex on your machine to a gateway that someone runs for you.
You need the address of that gateway, here `https://ai.example.com`, and the `aigw` binary.
Two commands do the rest, and you never see an API key.

## Get `aigw`

A release will carry one archive per system, named `aigw_<version>_<os>_<arch>`, on the [releases page](https://github.com/SpechtLabs/ai-gateway/releases).
No release has been published yet, so build the binary from the repository, which needs [mise](https://mise.jdx.dev):

```bash
git clone https://github.com/SpechtLabs/ai-gateway.git
cd ai-gateway
mise install
mise run build
```

The result is `bin/aigw`.
Put it somewhere on your `PATH` and leave it there: the coding agents call it by its absolute path every time they need a token.

## Sign in and set up

```bash
aigw login https://ai.example.com
aigw setup
```

`aigw login` asks the gateway where to sign in, opens your browser, and keeps the session in the keychain of your operating system.
`aigw token` renews it when needed, so you sign in again only when your company ends the session.

`aigw setup` writes the gateway into `~/.claude/settings.json` and `~/.codex/config.toml`.
It changes only its own entries and keeps each file as it was beside it, with the ending `.bak`.
`aigw setup --dry-run` shows the lines it would change and writes nothing.
`aigw setup` connects the programs it finds on the machine. To connect one before its first start, name it: `aigw setup codex`.
`aigw setup --remove` takes the gateway out of the files again, puts back what it replaced, such as your earlier `model_provider`, and leaves everything else in them.

`aigw status` shows whether you are signed in, whether the gateway answers and which programs are connected, each with the command that fixes it.

If the gateway doesn't say where to sign in, pass it yourself:

```bash
aigw login --issuer https://login.example.com --client-id <client-id>
aigw setup --gateway https://ai.example.com
```

## Check that it works

```console
$ aigw token | cut -c1-12
eyJhbGciOiJS
$ curl -s https://ai.example.com/v1/models -H "Authorization: Bearer $(aigw token)"
{"data":[{"id":"claude-sonnet-5-5","object":"model", ...
```

A token that starts with `eyJ` and a list of models mean that the sign-in and the gateway both work.
Now start Claude Code or Codex again and type `/model`.
The list comes from the gateway each time, so nothing on your machine changes when your admin adds a model or your groups change.

The web UI has the same steps with your gateway's address filled in, on its **Connect** page.
Its **Models** page shows every model, what it costs, where it runs, and whether you may use it.

## What setup writes

You can also make these entries by hand.

### Claude Code

`~/.claude/settings.json`, or `settings.json` in `CLAUDE_CONFIG_DIR` if you set that, with the absolute path of `aigw`:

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

`~/.codex/config.toml`, or `config.toml` in `CODEX_HOME` if you set that.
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
| 429 | Your budget is used up, you have too many requests running at once, or every provider is at its limit | The message says which one, and when the budget starts over |

Give your admin the `X-Aigw-Request-Id` of the answer if the message doesn't help.
[Troubleshooting](../guides/troubleshooting.md) lists every message with its cause.
