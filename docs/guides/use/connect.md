---
title: Connect your coding agents
icon: mdi:connection
---

This guide connects the coding agents on your machine to a gateway that someone runs for you: Claude Code, Codex, OpenCode, Kilo Code, Pi and Zed.
Two commands do it, and you never see an API key.

You need the address of the gateway, here `https://ai.example.com`, and a browser on the machine.
Without a browser, as over SSH, follow [Sign in without a browser or a keychain](headless.md) for the sign-in and come back for the rest.

## Get aigw

Every release has one archive per system, for macOS and Linux on Intel and ARM.
Choose yours:

<Releases repo="SpechtLabs/ai-gateway" />

The same archives are on the [releases page](https://github.com/SpechtLabs/ai-gateway/releases), named `aigw_<version>_<os>_<arch>.tar.gz`.

1. Unpack the archive and put `aigw` on your `PATH`:

   ```bash
   tar -xzf aigw_*_darwin_arm64.tar.gz aigw
   sudo mv aigw /usr/local/bin/
   aigw version
   ```

1. Leave it there. The coding agents call it by its absolute path every time they need a token.

To check a download first, verify the signature of `checksums.txt`, which every release has and which the release workflow signs without a stored key, and then the archive against it:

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

## Sign in and set up

1. Sign in with the address of the gateway:

   ```console
   $ aigw login https://ai.example.com
   Opening your browser to sign in. If it doesn't open, go to this address yourself:

     https://login.example.com/authorize?...

   Waiting for you to finish in the browser. Ctrl-C stops.
   You are signed in as eva@example.com.
   Run `aigw setup` to connect your coding agents to https://ai.example.com.
   ```

   `aigw` asks the gateway where to sign in, opens your browser, and keeps the session in the keychain of your operating system.
   It renews the token when needed, so you sign in again only when your company ends the session.

1. Look at what the setup would change, if you want to see it first:

   ```bash
   aigw setup --dry-run
   ```

   It prints the lines that would change in each file and writes nothing.

1. Connect the programs:

   ```console
   $ aigw setup
   Claude Code now uses https://ai.example.com.
     changed  /home/eva/.claude/settings.json
     before   /home/eva/.claude/settings.json.bak
   Codex now uses https://ai.example.com.
     changed  /home/eva/.codex/config.toml
     before   /home/eva/.codex/config.toml.bak
   Not on this machine: OpenCode (opencode), Kilo Code (kilo), Pi (pi), Zed (zed).
     `aigw setup <name>` connects one anyway, before its first start.

   Start the programs again, then pick a model with `/model`. `aigw status` checks the connection.
   ```

   `aigw setup` writes the gateway into the settings file of each of the six programs it finds.
   It changes only its own entries, leaves your comments where they are, and keeps each file as it was beside it, with the ending `.bak`.
   No file ever gets a token: each program either runs `aigw token` when it needs one, or you start it with `aigw run`, which hands it a fresh one.

1. Start the programs again.
   Kilo Code and Zed can't run a command for their token, so start them through `aigw`, and again when the gateway answers 401 because the token they started with has run out:

   ```bash
   aigw run -- kilo
   aigw run -- code    # for the Kilo extension in VS Code
   aigw run -- zed
   ```

To connect a program before its first start, name it: `aigw setup codex`.
[What setup writes](../../reference/client-setup.md) shows the entries of every program, with what each one needs, and you can make them by hand from there.

If the gateway doesn't say where to sign in, `aigw login` tells you, and you pass it yourself:

```bash
aigw login --issuer https://login.example.com --client-id <client-id>
aigw setup --gateway https://ai.example.com
```

## Check that it works

`aigw status` shows whether you are signed in, whether the gateway answers and which programs are connected, each with the command that fixes it:

```console
$ aigw status
Sign-in      signed in as eva@example.com
Gateway      https://ai.example.com answers, with 12 models for you
Claude Code  connected: /home/eva/.claude/settings.json
Codex        connected: /home/eva/.codex/config.toml
OpenCode     not on this machine
Kilo Code    not on this machine
Pi           not on this machine
Zed          not on this machine
```

It fails while a step is left, so a script can test it.
A note doesn't make it fail, such as Codex needing its model named over plain HTTP.
A program that is on your machine and that you left out is a note too, once another one is connected.

To test the sign-in and the gateway without a coding agent:

```console
$ aigw token | cut -c1-12
eyJhbGciOiJS
$ curl -s https://ai.example.com/v1/models -H "Authorization: Bearer $(aigw token)"
{"data":[{"id":"claude-sonnet-5-5","object":"model", ...
```

A token that starts with `eyJ` and a list of models mean that both work.

Then start Claude Code or Codex and type `/model`.
For these two the list comes from the gateway each time, so nothing on your machine changes when your admin adds a model or your groups change.
OpenCode, Kilo Code, Pi and Zed keep the list in their file: run `aigw setup` again when your models change, and `aigw status` tells you when a file is behind.

The web UI has the same steps with your gateway's address filled in, on its **Connect** page.
Its **Models** page shows every model, what it costs, where it runs, and whether you may use it.

## Connect another program

Any program or SDK for the Anthropic or the OpenAI API works.
`aigw setup --env` prints the variables their SDKs read, as lines for your shell, and writes nothing:

```console
$ aigw setup --env
export OPENAI_BASE_URL=https://ai.example.com/v1
export OPENAI_API_KEY="$(/usr/local/bin/aigw token)"
export ANTHROPIC_BASE_URL=https://ai.example.com
export ANTHROPIC_AUTH_TOKEN="$(/usr/local/bin/aigw token)"
```

The command prints a few lines of comment above these, left out here.
In fish the lines are `set -gx` lines, and `--output json` gives the same as data.

1. Set the variables where you start the program, for example in a small script that runs `eval "$(aigw setup --env)"` and then the program.
1. Don't put them into your shell's profile. The token in them is the one of your sign-in at that moment and ends when your identity provider says, often after an hour. Claude Code would also send a token from `ANTHROPIC_AUTH_TOKEN` in place of your sign-in, and `aigw status` calls that a problem.

A program that can run a command for its key should run `aigw token` itself.
`GET /v1/models` lists what you may use.

## If you used another gateway before

`aigw setup` replaces what a setup for LiteLLM or another gateway left in the two files, and remembers it, so that `aigw setup --remove` puts it back:

- In Claude Code's settings, `ANTHROPIC_BASE_URL` under `env` becomes this gateway, and an `ANTHROPIC_AUTH_TOKEN` or `ANTHROPIC_API_KEY` beside it is taken out, because Claude Code would send that key in place of your sign-in.
- In Codex's configuration, `model_provider` becomes `aigw`, and the table of the old provider stays where it is.

`aigw setup --dry-run` shows these lines before anything changes, with the value of a key hidden:

```console
$ aigw setup --dry-run
Claude Code: /home/eva/.claude/settings.json would change:
  {
    "env": {
-     "ANTHROPIC_BASE_URL": "https://litellm.example.com",
-     "ANTHROPIC_AUTH_TOKEN": "<hidden>"
+     "ANTHROPIC_BASE_URL": "https://ai.example.com",
...
  note     ANTHROPIC_AUTH_TOKEN was in the file and would have kept Claude Code from using the gateway, so it is taken out. `aigw setup --remove` puts it back.
```

What `aigw` can't change is your shell.
If `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_API_KEY` or `CLAUDE_CODE_USE_BEDROCK` is set in your shell's profile, or a Codex profile names another provider, `aigw setup` and `aigw status` say which line to remove.
Remove it and open a new terminal.

## Disconnect

`aigw setup --remove` takes the gateway out of the files again, puts back what it replaced, such as your earlier `model_provider`, and leaves everything else in them.
`aigw logout` removes the session from this machine; your company account stays signed in in the browser.

If a command fails, [the command line](../operate/troubleshooting.md#the-command-line) lists the messages of `aigw` with what to do, and [Find out why a request was refused](refused-request.md) is for a request the gateway turned down.
