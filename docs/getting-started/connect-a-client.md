---
title: Connect your coding agents
order: 10
icon: mdi:connection
---

This tutorial connects the coding agents on your machine to a gateway that someone runs for you: Claude Code, Codex, OpenCode, Kilo Code, Pi and Zed.
You need the address of that gateway, here `https://ai.example.com`, and the `aigw` binary.
Two commands do the rest, and you never see an API key.

## Get `aigw`

Every release has one archive per system, for macOS and Linux on Intel and ARM.
Choose yours, unpack it, and put `aigw` on your `PATH`:

<Releases repo="SpechtLabs/ai-gateway" />

The same archives are on the [releases page](https://github.com/SpechtLabs/ai-gateway/releases), named `aigw_<version>_<os>_<arch>.tar.gz`:

```bash
tar -xzf aigw_*_darwin_arm64.tar.gz aigw
sudo mv aigw /usr/local/bin/
aigw version
```

Each release also has `checksums.txt`, signed in the release workflow without a stored key.
To check a download, verify the signature of the list and then the archive against it:

```bash
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github.com/SpechtLabs/ai-gateway/\.github/workflows/release\.yaml@' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --check --ignore-missing checksums.txt
```

The container image `ghcr.io/spechtlabs/ai-gateway` has the same binary and is what a deployment runs.
A client needs the binary only.

### Build it yourself

With [mise](https://mise.jdx.dev), the repository builds the same binary:

```bash
git clone https://github.com/SpechtLabs/ai-gateway.git
cd ai-gateway
mise install
mise run web:build
mise run build
```

The result is `bin/aigw`.
Without `mise run web:build` the binary has no web UI in it, which a client doesn't need: a gateway started from it answers `/ui/` with 503.

Put it somewhere on your `PATH` and leave it there: the coding agents call it by its absolute path every time they need a token.

## Sign in and set up

```bash
aigw login https://ai.example.com
aigw setup
```

`aigw login` asks the gateway where to sign in, opens your browser, and keeps the session in the keychain of your operating system.
`aigw token` renews it when needed, so you sign in again only when your company ends the session.

`aigw setup` writes the gateway into the settings file of each of the six programs it finds, such as `~/.claude/settings.json` and `~/.codex/config.toml`.
It changes only its own entries, leaves your comments where they are, and keeps each file as it was beside it, with the ending `.bak`.
No file ever gets a token: each program either runs `aigw token` when it needs one, or you start it with `aigw run`, which hands it a fresh one.
`aigw setup --dry-run` shows the lines it would change and writes nothing.
`aigw setup` connects the programs it finds on the machine. To connect one before its first start, name it: `aigw setup codex`.
`aigw setup --remove` takes the gateway out of the files again, puts back what it replaced, such as your earlier `model_provider`, and leaves everything else in them.

`aigw status` shows whether you are signed in, whether the gateway answers and which programs are connected, each with the command that fixes it.
It fails while a step is left, and a note, such as Codex needing its model named over plain HTTP, doesn't make it fail.
A program that is on your machine and that you left out is a note too, once another one is connected.

If the gateway doesn't say where to sign in, pass it yourself:

```bash
aigw login --issuer https://login.example.com --client-id <client-id>
aigw setup --gateway https://ai.example.com
```

## On a machine without a browser

Over SSH, in a container or on a build server, no browser can come back to `aigw`.
Sign in with a code instead:

```console
$ aigw login https://ai.example.com --device
To sign in, open this address on your phone or another computer:

  https://login.example.com/device

and type this code there:

  ABCD-EFGH

The code works for 15 minutes. Waiting for you to finish there. Ctrl-C stops.
You are signed in as eva@example.com.
```

This needs an identity provider that offers the device code flow, and an app there that allows it.
If yours doesn't, `aigw login` says so, and `aigw login --no-browser` is the other way: it prints an address to open on another machine, and you paste the address that browser ends on back into the terminal.

## On a machine without a keychain

macOS, Windows and a Linux desktop keep the session in their keychain, which encrypts it and unlocks with your login.
A server, a container and a runner of a pipeline have no keychain.
There, and only there, `aigw login` keeps the session in a file and tells you so:

```text
This machine has no keychain, so your session is kept in /home/eva/.local/state/aigw/session.json, which only you can read.
Whoever gets that file can use the gateway as you. `aigw logout` deletes it.
```

The trade is this.
The file has the mode `0600` in a directory with `0700`, so other users of the machine can't read it, but nothing encrypts it: root, a backup of your home directory, and anyone who copies the disk can.
The session in it is a refresh token, which works until your company ends the session or you run `aigw logout`.
So sign out when you are done on a shared machine, and for a pipeline prefer a token of its own in `AIGW_TOKEN` to a person's session.

`aigw` never uses the file where a keychain answers, and refuses a file that others can read.
`XDG_STATE_HOME` moves it, and `aigw status` names it while it is in use.

## If you used another gateway before

`aigw setup` replaces what a setup for LiteLLM or another gateway left in the two files, and remembers it, so that `aigw setup --remove` puts it back:

- In Claude Code's settings, `ANTHROPIC_BASE_URL` under `env` becomes this gateway, and an `ANTHROPIC_AUTH_TOKEN` or `ANTHROPIC_API_KEY` beside it is taken out, because Claude Code would send that key in place of your sign-in.
- In Codex's configuration, `model_provider` becomes `aigw`, and the table of the old provider stays where it is.

`aigw setup --dry-run` shows these lines before anything changes, with the value of a key hidden.

What `aigw` can't change is your shell.
If `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_API_KEY` or `CLAUDE_CODE_USE_BEDROCK` is set in your shell's profile, or a Codex profile names another provider, `aigw setup` and `aigw status` say which line to remove.

## Check that it works

```console
$ aigw token | cut -c1-12
eyJhbGciOiJS
$ curl -s https://ai.example.com/v1/models -H "Authorization: Bearer $(aigw token)"
{"data":[{"id":"claude-sonnet-5-5","object":"model", ...
```

A token that starts with `eyJ` and a list of models mean that the sign-in and the gateway both work.
Now start Claude Code or Codex again and type `/model`.
For these two the list comes from the gateway each time, so nothing on your machine changes when your admin adds a model or your groups change.
OpenCode, Kilo Code, Pi and Zed keep the list in their file: run `aigw setup` again when your models change, and `aigw status` tells you when a file is behind.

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

### OpenCode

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

### Kilo Code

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

### Pi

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

### Zed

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

### MCP servers

If your gateway has [MCP servers](../guides/mcp-servers.md), `aigw setup` writes an entry for each one you may use into Claude Code, Codex and OpenCode.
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

### The API each model is used through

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

### What a model can do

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

### The version of the setup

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

An admin asks for a version in the request policy.
This rule lets builds between releases through and refuses a setup older than 1.2.0:

```sigil
let development = setup.version like "*-dev" or setup.version like "*-dev.*"

when setup.tool == "aigw" and not development and older_than(setup.version, "1.2.0") {
  deny(reason: setup_too_old, message: "Update aigw, run `aigw setup`, then start a new session.")
}
```

[Guardrails become policies](../guides/migrate-from-litellm.md#guardrails-become-policies) has the rest of such a policy, with the rule for a program that was set up by hand and sends no header.

## Other programs

Any program or SDK for the Anthropic or the OpenAI API works.
`aigw setup --env` prints the variables their SDKs read, as lines for your shell, and writes nothing:

```console
$ aigw setup --env
export OPENAI_BASE_URL=https://ai.example.com/v1
export OPENAI_API_KEY="$(/path/to/aigw token)"
export ANTHROPIC_BASE_URL=https://ai.example.com
export ANTHROPIC_AUTH_TOKEN="$(/path/to/aigw token)"
```

The command prints a few lines of comment above these, left out here, which say what the next paragraph says.
In fish the lines are `set -gx` lines, and `--output json` gives the same as data.
The token in these variables is the one of your sign-in at that moment and ends when your identity provider says, often after an hour.
So set them where you start the program, for example in a small script, and not in your shell's profile: Claude Code would send a token from `ANTHROPIC_AUTH_TOKEN` in place of your sign-in, and `aigw status` calls that a problem.
A program that can run a command for its key should run `aigw token` itself.
`GET /v1/models` lists what you may use.

## Your budget in the status line

`aigw usage get --output statusline` prints one line for the status line of a coding agent: what you spent of the budget that is closest to its limit, and when it starts over.

```console
$ aigw usage get --output statusline
$42.15 of $100.00 weekly, resets in 2d 1h
```

For Claude Code, add this to `~/.claude/settings.json`, as its page on the [status line](https://code.claude.com/docs/en/statusline) describes:

```json
{
  "statusLine": {
    "type": "command",
    "command": "/path/to/aigw usage get --output statusline",
    "refreshInterval": 60
  }
}
```

Claude Code runs the command after every answer, and with `refreshInterval` every 60 seconds as well, so the time to the reset keeps moving while you read.
The command asks the gateway at most once in three minutes and keeps the answer in `aigw/statusline.json` below your cache directory, so running it often costs nothing.
While you are signed out or the gateway doesn't answer, it prints nothing and still exits with 0, so the status line is empty and nothing else breaks.
To put it next to something else, call it from your own script: `echo "$(git branch --show-current) | $(aigw usage get --output statusline)"`.

## If a request is refused

| Status | Meaning | Do this |
|---|---|---|
| 401 | The token is missing or expired | Run `aigw login` |
| 403 | Your groups don't include this model, a rule refused the request, or no provider can prove zero data retention | Read the message, it says which one |
| 429 | Your budget is used up, you have too many requests running at once, or every provider is at its limit | The message says which one, and when the budget starts over |

Give your admin the `X-Aigw-Request-Id` of the answer if the message doesn't help.
[Troubleshooting](../guides/troubleshooting.md) lists every message with its cause.
