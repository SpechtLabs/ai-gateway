---
title: Use MCP servers through the gateway
icon: mdi:tools
---

Your gateway can stand in front of MCP servers the way it stands in front of models.
This guide gives your coding agent the servers you may use, and connects your own account where a server wants one.

You need `aigw` and a sign-in, as in [Connect your coding agents](connect.md).

## Give your coding agent the servers

1. Run the setup, or run it again if you ran it before your gateway had servers:

   ```console
   $ aigw setup
   Claude Code already uses https://ai.example.com.
     file     /home/eva/.claude/settings.json
   Claude Code now has the MCP servers of https://ai.example.com.
     wrote    /home/eva/.claude.json
   MCP servers in Claude Code: github, linear, handbook.
     `aigw mcp list` says which of them want your own account.
   ```

1. Start the coding agent again.

`aigw setup` writes an entry for each server you may use into Claude Code, Codex and OpenCode.
An entry is named `aigw-` and the server's name, as `aigw mcp list` shows it, so it can't take the place of a server of your own.
No entry holds a token: the program gets the header from `aigw` whenever it connects, from the same sign-in as for the models.
[What setup writes](../../reference/client-setup.md#mcp-servers) shows the entry of each program.

Kilo Code, Pi and Zed get no entry.
They can send a header only if it stands in their file or in their environment, and the gateway takes nothing but the short-lived token of your sign-in.
`aigw setup` says so in one line when it connects one of them.

Run `aigw setup` again when your servers change: it adds the new ones and removes the entry of a server that is gone, and `aigw status` tells you when a file is behind.
A server named `aigw-` that you added yourself, with another way to sign in, is never touched.

## See your servers

```console
$ aigw mcp list
NAME      STATUS         ADDRESS                              TITLE
github    not connected  https://ai.example.com/mcp/github    GitHub
handbook  ready          https://ai.example.com/mcp/handbook  Engineering handbook

Connect your account with `aigw mcp connect github`.
```

| Status | Means |
|---|---|
| `ready` | The server needs nothing from you |
| `connected` | The server wants your own account, and the gateway has your sign-in there |
| `not connected` | The server wants your own account. Run `aigw mcp connect` with its name |
| `sign-in ended` | The server stopped accepting the sign-in the gateway had for you. Connect again |

`ADDRESS` is what a coding agent connects to.
The same list is under **Tools** in the web UI.

## Connect your own account

A server such as GitHub acts as you, so it asks you once.

1. Run the command with the server's name:

   ```console
   $ aigw mcp connect github
   Sign in at github and allow the gateway, at this address:

     https://github.example/login/oauth/authorize?state=once

   It works once and for ten minutes. Waiting for you to finish in the browser. Ctrl-C stops the waiting.
   ```

1. Sign in to the server in the browser that opened, and allow the gateway.
   The page then comes back to the gateway's web UI, which asks you to sign in if you aren't: a sign-in only counts in the browser of the person who started it.

1. Go back to the terminal:

   ```console
   Connected github. Your coding agent can use it now: ask it again.
   ```

Ctrl-C stops the waiting and not the sign-in: finish in the browser and it still counts.
On a machine without a browser, `--no-browser` only prints the address, to open on another one.

You can also start from the coding agent.
Until you have connected, it sees one tool on that server, named `connect`, and calling it returns a link to the same page.

The gateway keeps what the server hands back, encrypted, for your requests alone.

## Disconnect your account

```console
$ aigw mcp disconnect github
Disconnected github. The gateway deleted your sign-in.
The server has no way to take the permission back from here: it still lists the
gateway among the apps you allowed. Remove it in your account settings there if
you want it gone too.
```

The gateway deletes your sign-in at once, so no coding agent can use the server as you any more, and asks the server to stop accepting it.
Not every server has a way to hear that, and the command says whether it did.

## Add an entry by hand

For a program that `aigw setup` doesn't write, take the address from `aigw mcp list` and let the program run `aigw mcp headers` for the header.
This is the entry for Claude Code, in `~/.claude.json`:

```json
{
  "mcpServers": {
    "aigw-docs": {
      "type": "http",
      "url": "https://ai.example.com/mcp/docs",
      "headersHelper": "/usr/local/bin/aigw mcp headers"
    }
  }
}
```

`aigw mcp headers` prints the header as the JSON object that Claude Code's `headersHelper` and Codex's `http_headers_helper` ask a command for.
Its output is a secret: it holds the token of your sign-in.

Don't put the entry into a project's `.mcp.json`.
A helper there runs without your credentials, and `Bearer ${ANTHROPIC_AUTH_TOKEN}` in `headers` is sent empty, because Claude Code blanks its own credential variables there.

## Use all servers at one address

`<gateway>/mcp`, without a server behind it, is every server you may use as one.
Its list of tools holds the tools of all of them, each named `<server>_<tool>`.

```json
{
  "mcpServers": {
    "aigw": {
      "type": "http",
      "url": "https://ai.example.com/mcp",
      "headersHelper": "/usr/local/bin/aigw mcp headers"
    }
  }
}
```

One entry is less to keep, and a server your admin adds later shows up without a change to the file.
`aigw setup` still writes one entry per server, because that works best in a coding agent: it shows which server a tool belongs to, you can switch one server off, and a server's failure takes down only its own tools.
Use the combined address where one entry matters more than that, such as an agent that runs without a person.

It differs from a server's own address in these ways:

- It has tools and nothing else. For resources and prompts, connect to the server.
- A server that doesn't answer within ten seconds is missing from the list, and nothing says so.
- A server you haven't connected shows one tool, `<server>_connect`, whose description says how to connect.
- A notification from the client, such as a cancellation, reaches no server. The call ends when the client closes the request.
- Some clients cut a tool's name at 64 characters together with the name of the entry, which leaves the tool about 40.

### Two tools in place of all

A client that writes every tool definition into the model's context pays for all of them on every turn.
For such a client, add `?tools=search` to the combined address: `https://ai.example.com/mcp?tools=search`.
The list of tools then holds two, whatever the number of servers:

| Tool | Arguments | What it does |
|---|---|---|
| `search_tools` | `query`, and `limit` from 1 to 25, 8 if left out | Returns the tools that match the words of the query, the best first, each with its name `<server>_<tool>`, its description and its input schema |
| `call_tool` | `name`, `arguments` | Calls a tool by a name that `search_tools` returned |

The search is by keywords, not by meaning: `create issue` finds a tool named `create_issue` or `createIssue`, and `repo` finds `repository`, but `ticket` doesn't find `issue`.

Don't use this with Claude Code, Codex, Cursor or VS Code.
They keep tool definitions out of the context by themselves and search them on their own, and two tools in front would hide the real ones from that search.
Use it for an agent you build on a model's API, or when you have more servers than fit comfortably into the context.

Two things change for you:

- Every call takes the model two steps the first time, and the client shows `call_tool` where it would show the tool's name. A permission you grant in the client is for `call_tool`, so for every tool behind it.
- Any other value of `tools` is refused with HTTP 400, so that a misspelled address doesn't hand the client every tool.

[How the MCP gateway works](../../understanding/mcp-gateway.md) explains what the gateway does with a call at either address.

## Let a program sign in by itself

Some programs can't run a helper.
If your admin [turned it on](../mcp/sign-in.md#let-programs-sign-in-at-the-gateway-by-themselves), such a program needs nothing but the server's address, `<gateway>/mcp/<server>`:

1. Add the address to the program as a remote MCP server.
1. The program opens your browser at the gateway. Sign in if you aren't.
1. The gateway's page says which program asks, which server it wants, where the answer goes and how long a yes lasts. Allow it, or don't.

The program then holds a token that works at this one server, as you, and is of no use for models or at another server.

To see what you allowed, and take one away:

```console
$ aigw mcp programs
ID                                    PROGRAM  SERVER  ALLOWED     LAST USED         ASKS AGAIN
0196f3a2-7c10-7d4e-9b3a-5e6f7a8b9c00  Cursor   github  2026-12-23  2026-12-23 10:20  2027-01-22

`aigw mcp forget <id>` takes one away.
$ aigw mcp forget 0196f3a2-7c10-7d4e-9b3a-5e6f7a8b9c00
```

What the program holds stops working within seconds, and it has to ask again.
Your own sign-in at the server stays; `aigw mcp disconnect` removes that.
The same list is under **Tools**, **Programs** in the web UI.
