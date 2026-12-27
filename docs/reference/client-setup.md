---
title: What setup writes
icon: mdi:file-document-edit-outline
---

`aigw setup` writes the gateway into the settings file of each coding agent it knows.
This page lists the entries, file by file, with `https://ai.example.com` as the gateway and `/path/to/aigw` as the absolute path of the binary.
[Connect your coding agents](../guides/use/connect.md) is the guide that runs the command.
You can also make these entries by hand.

## The files

| Program | Name for `aigw setup` | File | Moved by | Token |
| --- | --- | --- | --- | --- |
| Claude Code | `claude-code` | `~/.claude/settings.json`, and `~/.claude.json` for MCP servers | `CLAUDE_CONFIG_DIR` | runs `aigw token` |
| Codex | `codex` | `~/.codex/config.toml` | `CODEX_HOME` | runs `aigw token` |
| OpenCode | `opencode` | `~/.config/opencode/opencode.jsonc`, or `opencode.json` if that is the file you have | `XDG_CONFIG_HOME` | runs `aigw token --helper opencode` |
| Kilo Code | `kilo` | `~/.config/kilo/kilo.jsonc`, or `kilo.json` if that is the file you have | `XDG_CONFIG_HOME` | reads `AIGW_API_KEY`, set by `aigw run` |
| Pi | `pi` | `~/.pi/agent/models.json` | `PI_CODING_AGENT_DIR` | runs `aigw token` for every request |
| Zed | `zed` | `~/.config/zed/settings.json`, on Windows `Zed/settings.json` below `APPDATA` | `XDG_CONFIG_HOME` and `FLATPAK_XDG_CONFIG_HOME`, on Linux | reads `AIGW_API_KEY` and `AIGW_CLAUDE_API_KEY`, set by `aigw run` |

What holds for every file:

- Only the gateway's entries change. Everything else stays as it was written, comments included.
- The file as it was is kept beside it, with the ending `.bak`.
- No file gets a token.
- `aigw setup --dry-run` prints the lines that would change and writes nothing.
- `aigw setup --remove` takes the entries out and puts back what they replaced.
- Without a name, the command writes the files of the programs it finds on the machine. With a name it writes that program's file, also before the program's first start.

## What setup replaces

`aigw setup` replaces what a setup for another gateway left in a file, and remembers it, so that `aigw setup --remove` puts it back.

| File | Entry | What happens |
| --- | --- | --- |
| Claude Code's settings | `env.ANTHROPIC_BASE_URL` | becomes this gateway |
| Claude Code's settings | `env.ANTHROPIC_AUTH_TOKEN`, `env.ANTHROPIC_API_KEY` | taken out, because Claude Code would send the key in place of the sign-in |
| Codex's configuration | `model_provider` | becomes `aigw`. The table of the old provider stays |

`--dry-run` shows these lines with the value of a key hidden.

`aigw setup` and `aigw status` report what they can't change, each as a problem that makes `aigw status` fail:

| In the shell | Effect |
| --- | --- |
| `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_API_KEY` | Claude Code sends it in place of the sign-in at the gateway |
| `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX`, `CLAUDE_CODE_USE_FOUNDRY` | Claude Code talks to that cloud and not to the gateway |

A Codex profile that names another provider is reported the same way.

## Claude Code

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

## Codex

`~/.codex/config.toml`, or `config.toml` in `CODEX_HOME` if you set that.
Codex ignores these settings in the `.codex` directory of a project.

```toml
model_provider = "aigw"

[model_providers.aigw]
name = "AI gateway"
base_url = "https://ai.example.com/v1"
wire_api = "responses"
supports_standalone_web_search = true

[model_providers.aigw.auth]
command = "/path/to/aigw"
args = ["token"]
refresh_interval_ms = 50000
```

With `supports_standalone_web_search`, the newer GPT models can search the web.
Codex runs those searches itself and sends them to the gateway, see [web search](../understanding/web-search.md#searches-that-codex-runs-itself).

Codex reads every model from the gateway and starts with the one your admin made its default, so the file names no model.
It only asks a gateway whose address starts with `https`.

## OpenCode

`~/.config/opencode/opencode.jsonc`, or `opencode.json` if that is the file you have, below `XDG_CONFIG_HOME` if you set that.
The entries are in the format of OpenCode 2, from its pages on [providers](https://opencode.ai/docs/providers/) and on [identities](https://opencode.ai/docs/enterprise/):

```json
{
  "identities": {
    "aigw": {
      "type": "command",
      "name": "AI gateway",
      "command": ["/path/to/aigw", "token", "--helper", "opencode"]
    }
  },
  "providers": {
    "aigw": {
      "name": "AI gateway",
      "package": "@opencode/ai/providers/openai-compatible",
      "identity": "aigw",
      "settings": { "baseURL": "https://ai.example.com/v1" },
      "models": {
        "claude-opus-5-5": {
          "name": "Claude Opus 5.5",
          "limit": { "context": 1000000, "output": 128000 },
          "package": "@opencode/ai/providers/anthropic-compatible"
        },
        "gpt-6.2-sol": { "name": "GPT-6.2 Sol", "package": "@opencode/ai/providers/openai-compatible/responses" },
        "glm-5.3": { "name": "GLM 5.3" }
      }
    }
  }
}
```

A model's own `package` is [the API each model is used through](#the-api-each-model-is-used-through).
Where the gateway knows what a model can do, the model also gets `capabilities` with `tools`, `input` and `output`; see [what a model can do](#what-a-model-can-do).
OpenCode runs the command of the identity and sends what it prints as the bearer token.
`--helper opencode` makes `aigw token` say when the token ends, so OpenCode asks again in time and you never see a 401 from a token it kept too long.
This needs OpenCode 2.6 or later; an older one doesn't know `identities`.
Pick a model with `/models`; they are listed as `aigw/<name>`.

## Kilo Code

`~/.config/kilo/kilo.jsonc`, or `kilo.json` if that is the file you have.
The terminal program and the extensions for VS Code and JetBrains read the same file from version 1.0 on.
The format is the one of Kilo's page on [OpenAI-compatible providers](https://kilo.ai/docs/ai-providers/openai-compatible):

```json
{
  "provider": {
    "aigw": {
      "npm": "@ai-sdk/openai-compatible",
      "name": "AI gateway",
      "options": {
        "baseURL": "https://ai.example.com/v1",
        "apiKey": "{env:AIGW_API_KEY}"
      },
      "models": {
        "claude-opus-5-5": {
          "name": "Claude Opus 5.5",
          "limit": { "context": 1000000, "output": 128000 },
          "provider": { "npm": "@ai-sdk/anthropic" }
        },
        "gpt-6.2-sol": { "name": "GPT-6.2 Sol", "provider": { "npm": "@ai-sdk/openai" } },
        "glm-5.3": { "name": "GLM 5.3" }
      }
    }
  }
}
```

A model's own `provider.npm` is [the API each model is used through](#the-api-each-model-is-used-through).
Where the gateway knows what a model can do, the model also gets `tool_call`, `reasoning`, `attachment` and `modalities.input`; see [what a model can do](#what-a-model-can-do).
Kilo has no setting that runs a command for the key.
It can read a variable of its environment, which is what `{env:AIGW_API_KEY}` says, so start it with `aigw run`:

```bash
aigw run -- kilo
aigw run -- code    # for the extension in VS Code
```

`aigw run` puts a fresh token into `AIGW_API_KEY` for that one program and changes nothing else in its environment.
Kilo reads the variable when it loads its settings, so it keeps the token it started with, and the token lasts as long as your identity provider says, often an hour.
A session that runs longer needs a restart: when the gateway answers 401, close Kilo and start it the same way again.
The extension only gets the variable when VS Code itself was started through `aigw run`.
A Kilo before version 1.0 keeps its settings elsewhere and isn't supported; `aigw setup` tells you when it finds one.

## Pi

`~/.pi/agent/models.json`, or `models.json` in `PI_CODING_AGENT_DIR` if you set that.
The format is in Pi's documentation on [models](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/models.md):

```json
{
  "providers": {
    "aigw": {
      "name": "AI gateway",
      "baseUrl": "https://ai.example.com/v1",
      "api": "openai-completions",
      "apiKey": "!/path/to/aigw token",
      "compat": {
        "sendSessionAffinityHeaders": true,
        "sessionAffinityFormat": "openai"
      },
      "models": [
        {
          "id": "claude-opus-5-5",
          "name": "Claude Opus 5.5",
          "api": "anthropic-messages",
          "baseUrl": "https://ai.example.com",
          "contextWindow": 1000000,
          "maxTokens": 128000
        },
        { "id": "gpt-6.2-sol", "name": "GPT-6.2 Sol", "api": "openai-responses" },
        { "id": "glm-5.3", "name": "GLM 5.3" }
      ]
    }
  }
}
```

A model's own `api` is [the API each model is used through](#the-api-each-model-is-used-through).
For the Messages API Pi adds `/v1/messages` to the address itself, so such a model gets the gateway's address without `/v1`.
Where the gateway knows what a model can do, the model also gets `input` and `reasoning`; see [what a model can do](#what-a-model-can-do).
A key that starts with `!` is a command, and Pi runs it for every request, so the token is always fresh.
The two lines under `compat` make Pi send the ID of its session, by which the gateway groups the requests of one conversation in your usage.
Pi prefers a key it saved itself to the one in this file: if you ever ran `/login` for a provider named `aigw`, run `/logout` for it.

## Zed

`~/.config/zed/settings.json`; on Linux below `XDG_CONFIG_HOME` if you set that.
The format is in Zed's documentation on [API access](https://zed.dev/docs/ai/use-api-access):

```json
{
  "language_models": {
    "openai_compatible": {
      "aigw": {
        "api_url": "https://ai.example.com/v1",
        "available_models": [
          {
            "name": "gpt-6.2-sol",
            "display_name": "GPT-6.2 Sol",
            "max_tokens": 400000,
            "capabilities": {
              "tools": true,
              "images": false,
              "parallel_tool_calls": false,
              "prompt_cache_key": false,
              "chat_completions": false
            }
          },
          { "name": "glm-5.3", "display_name": "GLM 5.3", "max_tokens": 200000 }
        ]
      }
    },
    "anthropic_compatible": {
      "aigw-claude": {
        "api_url": "https://ai.example.com",
        "available_models": [
          {
            "name": "claude-opus-5-5",
            "display_name": "Claude Opus 5.5",
            "max_tokens": 1000000,
            "max_output_tokens": 128000,
            "capabilities": { "tools": true, "images": true, "prompt_caching": true }
          }
        ]
      }
    }
  }
}
```

Zed gets the gateway as two providers, because it has one kind for the OpenAI API and one for Anthropic's Messages API, and [each model is used through the API that suits it](#the-api-each-model-is-used-through).
The models with the Messages API are under `aigw-claude`, whose address has no `/v1` because Zed adds `/v1/messages` itself; a second provider named `aigw` would be ignored.
With `prompt_caching` Zed marks what the provider should cache, as it does for Anthropic itself.
A model with the Responses API says `"chat_completions": false`, and Zed wants the other abilities next to it.
`tools` and `images` are [what the gateway knows about the model](#what-a-model-can-do), and Zed's own defaults where it knows nothing.
Zed needs version 1.8 or later for `anthropic_compatible`; `zed --version` shows yours. An older Zed ignores the block and shows only the models under `aigw`.
`aigw setup` doesn't turn on thinking for the models under `aigw-claude`: Zed wants a `mode` with a token budget for that, which the gateway doesn't know, so add it yourself where you want it.

Zed takes the key of a provider from its keychain or from a variable it names after the provider, here `AIGW_API_KEY` and `AIGW_CLAUDE_API_KEY`, and tells you not to put one into the file.
It can't run a command for it, so quit Zed and start it with `aigw run`, which sets both:

```bash
aigw run -- zed
```

Zed reads the variables once, when it starts.
So a session that runs longer than the token lasts, often an hour, needs a restart: when the gateway answers 401, quit Zed and start it the same way again.
Don't paste a token into Zed's settings window: that one goes into the keychain and is never renewed.

This is about Zed's own agent.
Claude Code and Codex that you run inside Zed as external agents read their own settings files, so `aigw setup claude-code` and `aigw setup codex` cover them, and they renew their token themselves.

Zed wants the size of the context window for every model, in `max_tokens`.
Where the gateway names none, `aigw setup` writes 128000 and says so; correct the number in the file if you know better, and later runs keep yours.

## MCP servers

If your gateway has [MCP servers](../guides/use/mcp.md), `aigw setup` writes an entry for each one you may use into Claude Code, Codex and OpenCode.
An entry is named `aigw-` and the server's name, as `aigw mcp list` shows it, so it can't take the place of a server of your own.
No entry holds a token: the program gets the header from `aigw` whenever it connects, from the same sign-in as for the models.

Claude Code keeps its MCP servers in `~/.claude.json`, or `.claude.json` in `CLAUDE_CONFIG_DIR` if you set that, and runs the command at every connection and again after a 401:

```json
{
  "mcpServers": {
    "aigw-github": {
      "type": "http",
      "url": "https://ai.example.com/mcp/github",
      "headersHelper": "/path/to/aigw mcp headers"
    }
  }
}
```

Claude Code writes its own state into that file too, so `aigw setup -o json` leaves its content out and `--dry-run` shows the lines that change.

Codex gets a table in `config.toml`:

```toml
[mcp_servers.aigw-github]
url = "https://ai.example.com/mcp/github"
http_headers_helper = "/path/to/aigw mcp headers"
```

OpenCode sends the token of the identity `aigw`, which the same file already has for the models:

```jsonc
{
  "mcp": {
    "servers": {
      "aigw-github": { "type": "remote", "url": "https://ai.example.com/mcp/github", "identity": "aigw" }
    }
  }
}
```

Run `aigw setup` again when your servers change: it adds the new ones and removes the entry of a server that is gone, and `aigw status` tells you when a file is behind.
`aigw setup --remove` takes the entries out with everything else.
A server named `aigw-` that you added yourself, with another way to sign in, is never touched.

Kilo Code, Pi and Zed get no entry.
They can send a header only if it stands in their file or in their environment, and the gateway takes nothing but the short-lived token of your sign-in.
`aigw setup` says so in one line when it connects one of them.

A server that wants your own account, such as GitHub, still needs `aigw mcp connect <server>` once.

## The API each model is used through

The gateway takes every model through OpenAI's chat completions API and translates where the provider speaks another one.
A translation can't carry everything: Claude's prompt caching and thinking belong to Anthropic's Messages API, and OpenAI's reasoning models keep their reasoning between turns only in the Responses API.
So the gateway's model list says which API suits a model best, and `aigw setup` tells each program that can speak it:

| Program | Messages API | Responses API |
| --- | --- | --- |
| OpenCode | `"package": "@opencode/ai/providers/anthropic-compatible"` on the model | `"package": "@opencode/ai/providers/openai-compatible/responses"` |
| Kilo Code | `"provider": { "npm": "@ai-sdk/anthropic" }` on the model | `"provider": { "npm": "@ai-sdk/openai" }` |
| Pi | `"api": "anthropic-messages"` and the address without `/v1` on the model | `"api": "openai-responses"` |
| Zed | the model is listed under `anthropic_compatible.aigw-claude` | `"chat_completions": false` in the model's `capabilities` |

A model without such a line is used through chat completions.
Claude Code only speaks the Messages API and Codex only the Responses API, and the gateway translates for the models that have another one.
When a model changes its API, the next `aigw setup` changes the line, and `aigw status` says that the file is behind until then.
A gateway that is too old to name the APIs leaves every model on chat completions, and leaves a line of your own alone.

## What a model can do

The gateway's model list also says, where the gateway knows it, whether a model reads images and PDF files, calls tools and thinks before it answers.
`aigw setup` writes that into the model's entry in each program's own words:

| Program | Fields of the model |
| --- | --- |
| OpenCode | `capabilities.tools`, and `image` and `pdf` in `capabilities.input` |
| Kilo Code | `tool_call`, `reasoning`, `attachment`, and `image` and `pdf` in `modalities.input` |
| Pi | `image` in `input`, and `reasoning` |
| Zed | `tools` and `images` in `capabilities` |

Where the gateway says nothing, the program keeps its own assumption and the field stays out.
OpenCode and Zed read their fields together or not at all: once the gateway knows one ability of a model, `aigw setup` writes the others too, with what the program would assume.
`aigw setup` remembers what it wrote: a line that is still as it wrote it follows the gateway when the gateway learns better, and a line you changed is yours and stays, as does one in a file whose record is lost.

## The version of the setup

`aigw setup` also makes each program send the header `X-Aigw-Setup` with every request, with the version of the `aigw` that wrote the file, as in `X-Aigw-Setup: aigw/1.2.3`.
The gateway records it next to the program's own name and version, and your admin can refuse a setup that is too old, which is how a fix in `aigw setup` reaches everyone.
A build that is no release sends `aigw/0.0.0-dev`.

| Program | Where the header is |
| --- | --- |
| Claude Code | `env.ANTHROPIC_CUSTOM_HEADERS`, as a line `X-Aigw-Setup: aigw/1.2.3` next to the lines of your own |
| Codex | the table `[model_providers.aigw.http_headers]` |
| OpenCode | `providers.aigw.headers` |
| Kilo Code | `provider.aigw.options.headers` |
| Pi | `providers.aigw.headers` |
| Zed | `custom_headers` of `language_models.openai_compatible.aigw` and of `anthropic_compatible.aigw-claude` |

A new `aigw` doesn't make you run the setup again.
`aigw status` calls a file connected when the version in this header is all that differs, and the next `aigw setup` writes the new version without listing the file as changed.
A file from an `aigw` that wrote no header yet is connected too; `aigw status` adds a note that `aigw setup` will write the header.
If your admin does ask for a newer setup, the gateway refuses the request and says so: update `aigw`, run `aigw setup` and start the program again.

An admin asks for a version in the request policy, as [Screen requests and secrets](../guides/policies/screening.md#require-your-setup-tool) describes.
This rule lets builds between releases through and refuses a setup older than 1.2.0:

```sigil
let development = setup.version like "*-dev" or setup.version like "*-dev.*"

when setup.tool == "aigw" and not development and older_than(setup.version, "1.2.0") {
  deny(reason: setup_too_old, message: "Update aigw, run `aigw setup`, then start a new session.")
}
```

[Guardrails become policies](../guides/deploy/migrate-from-litellm.md#guardrails-become-policies) has the rest of such a policy, with the rule for a program that was set up by hand and sends no header.

## Variables for other programs

`aigw setup --env` writes no file.
It prints these variables as lines for the shell, `export` lines or `set -gx` lines in fish, and the same as data with `--output json`:

| Variable | Value |
| --- | --- |
| `OPENAI_BASE_URL` | `https://ai.example.com/v1` |
| `OPENAI_API_KEY` | the output of `aigw token` |
| `ANTHROPIC_BASE_URL` | `https://ai.example.com` |
| `ANTHROPIC_AUTH_TOKEN` | the output of `aigw token` |

`aigw run -- <program>` starts a program with a fresh token in `AIGW_API_KEY` and `AIGW_CLAUDE_API_KEY`, and changes nothing else in its environment.
