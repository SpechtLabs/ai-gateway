---
title: Connect a coding agent
icon: mdi:connection
---

In this step you sign in at the gateway on your laptop the way a person signs in at a real one, and let `aigw` write the gateway into the settings of Claude Code.
At the end Claude Code gets its token by itself, its model picker shows the models of the gateway, and your session is in the web UI.

You need the running stack from [Run it on your laptop](quickstart.md), `aigw` on your `PATH` from [Write your first configuration](first-configuration.md#build-aigw), and [Claude Code](https://code.claude.com/docs/en/overview) version 2.1.300 or later.
`claude --version` shows yours; the request policy of the local stack refuses an older one and tells you to run `claude update`.

This step changes `~/.claude/settings.json` and `~/.claude.json`.
`aigw` keeps each file as it was beside it, and the last section takes the gateway out again.

## Sign in

```console
$ aigw login http://localhost:8080
Opening your browser to sign in. If it doesn't open, go to this address yourself:

  http://localhost:9000/authorize?...

Waiting for you to finish in the browser. Ctrl-C stops.
```

`aigw` asked the gateway where its people sign in, and the gateway named the mock issuer.
The page in your browser is titled **Mock sign-in**.
Enter `eva` as the user and `engineering` as the groups, and send the form.
The terminal goes on:

```console
You are signed in as eva@example.com.
Run `aigw setup` to connect your coding agents to http://localhost:8080.
```

A real identity provider asks for your company account at this point, and the rest is the same.
The session is in the keychain of your operating system now, and no file holds a token.

`aigw token` prints a token of that session, and gets a new one by itself when the old one is about to end:

```console
$ aigw token | cut -c1-12
eyJhbGciOiJS
$ curl -s localhost:8080/v1/models -H "Authorization: Bearer $(aigw token)"
{"data":[{"id":"claude-fable-5-2","object":"model", ...
```

This is the request from the quickstart, with the token of your sign-in in place of one you fetched by hand.

## Set up Claude Code

```console
$ aigw setup claude-code
Claude Code now uses http://localhost:8080.
  changed  /home/eva/.claude/settings.json
  before   /home/eva/.claude/settings.json.bak
Claude Code now has the MCP servers of http://localhost:8080.
  changed  /home/eva/.claude.json
  before   /home/eva/.claude.json.bak
...

Start the programs again, then pick a model with `/model`. `aigw status` checks the connection.
```

Your paths differ, and a file that didn't exist before is listed as `wrote` without a copy.
The second file is there because the local stack has a few mock MCP servers, and `aigw setup` gives Claude Code an entry for each one you may use.

Look at what it wrote into `~/.claude/settings.json`:

```json
{
  "apiKeyHelper": "/home/eva/ai-gateway/bin/aigw token",
  "env": {
    "ANTHROPIC_BASE_URL": "http://localhost:8080",
    "CLAUDE_CODE_API_KEY_HELPER_TTL_MS": "50000",
    "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1",
    "ANTHROPIC_CUSTOM_HEADERS": "X-Aigw-Setup: aigw/0.0.0-dev"
  }
}
```

The address is the gateway, and where a key would be there is a command: Claude Code runs `aigw token` whenever it needs a token and asks again after 50 seconds.
The file names the binary by its absolute path, so leave `bin/aigw` where it is while you use this setup.
What else was in your file is still there.

## Check it

```console
$ aigw status
Sign-in      signed in as eva@example.com
Gateway      http://localhost:8080 answers, with 8 models for you
Claude Code  connected: /home/eva/.claude/settings.json
...
```

The lines after these are the other programs `aigw` knows, each `not connected` or `not on this machine`.
If a line says that something is in the way, it comes with the command or the change that fixes it.
The usual one is an `ANTHROPIC_API_KEY` or `ANTHROPIC_AUTH_TOKEN` in your shell, which Claude Code would send in place of your sign-in.

## Use it

Start Claude Code in a new terminal and type `/model`.
The picker lists the models of the gateway, with Fable among them because you signed in with the group `engineering`.
Choose one and send a prompt:

```text
> Hi

This answer comes from the mock provider, not from a model. ...
```

The mock gives every prompt the same answer.
What you have checked is everything around it: Claude Code got a token from `aigw`, sent the request to the gateway, and the gateway let Eva use the model.

Open `http://localhost:8080/ui/` and sign in as `eva`.
The conversation is under **Sessions**, with its model, its tokens and what it cost.

## Disconnect again

The gateway on your laptop is gone once you stop the stack, so take it out of Claude Code's settings before you do:

```console
$ aigw setup --remove claude-code
Claude Code no longer uses the gateway.
  changed  /home/eva/.claude/settings.json
  before   /home/eva/.claude/settings.json.bak
...
$ aigw logout
```

`--remove` takes out the entries of `aigw` and puts back what they replaced.
`aigw logout` removes the session from the keychain.

## Next

At a real gateway the two commands are the same and the address is another one.
[Connect your coding agents](../guides/use/connect.md) covers the rest: Codex and the other programs, a machine without a browser, and what to do when another gateway was set up before.
