---
title: Put MCP servers behind the gateway
order: 45
icon: mdi:connection
---

A coding agent that talks to the gateway for its models can reach its MCP servers the same way.
The agent sends the token it already has, the gateway checks who that is and which servers they may use, and calls the server with a credential of its own.
The client's token never reaches the server.

This guide covers what works today: servers that need no sign-in, and servers with one credential that everyone shares.
Servers where every person signs in as themselves are [planned](../mcp-plan.md), along with tool rules and the audit pages.

## Add a server

```yaml
mcp:
  servers:
    docs:
      url: "https://mcp.docs.example.com/mcp"
      title: Documentation
      auth: service
      credential: "gcp-sm://mcp-docs-token"
```

The key, `docs` here, becomes part of the address: `https://<gateway>/mcp/docs`.
Keep it short.
Clients put it in front of every tool name, and some allow 60 characters for the two together.

With `auth: service` the gateway sends the secret as `Authorization: Bearer <secret>`.
Set `header: X-Api-Key`, or whatever the server expects, to send it bare in another header.

The gateway refuses to call private, loopback and link-local addresses.
A server's address is configuration today, but it will name further addresses once it has a sign-in of its own, and those must not lead into your network.
For a server that lives there on purpose, set `private: true`.

## Decide who may use it

Without `mcp.groups`, everyone who can sign in may use every server.
Groups work as they do for models:

```yaml
mcp:
  groups:
    common: [docs, git*]
    production: [deploy]
  access:
    default: [common]
    restricted: [production]
    grants:
      - { group: sre, servers: [common, production] }
```

A person who may not use a server gets the same answer as for a server that doesn't exist.
Blocking a user blocks their MCP requests on every replica within the two seconds it takes for inference.

## Connect a client

The client needs the address and the token from `aigw token`.
Claude Code runs a command for the header each time it connects, so the token is always fresh:

```json
{
  "mcpServers": {
    "docs": {
      "type": "http",
      "url": "https://aigw.example.com/mcp/docs",
      "headersHelper": "printf '{\"Authorization\":\"Bearer %s\"}' \"$(aigw token)\""
    }
  }
}
```

Put that into `~/.claude.json` or a `managed-mcp.json`.
A helper in a project's `.mcp.json` runs without the credentials of the person, and `Bearer ${ANTHROPIC_AUTH_TOKEN}` in `headers` is sent empty, because Claude Code blanks its own credential variables there.

Codex takes the same command as `http_headers_helper`, and OpenCode an `identities` entry of the kind `command`.

## What the gateway does with a request

It speaks two generations of the protocol to clients and to servers, and translates between them.

Revision `2026-07-28` has no sessions.
A client sends its revision with every request, and any replica answers.
Claude Code, OpenCode, Goose and Devin speak it.

The older revisions open with `initialize` and name a session in every request after it.
The gateway's session ID holds the revision and the time, tied to the person and the server by a digest, so every replica can check it and no replica owns a session.
An ID is good for 24 hours, after which the client gets a 404 and starts a new session by itself.

Towards the server the gateway asks once which revision it speaks.
For an older server it opens a session per person, and opens a new one if the server has forgotten it, without the client noticing.

| Passed on | Answered by the gateway | Not offered |
|---|---|---|
| Tools, resources, prompts, completions | `server/discover`, `initialize`, `ping` | The stream for messages outside of answers (`GET`, answered with 405) |
| Progress, on the stream of the call | Comment lines every 20 seconds while a stream is silent | Notices that a list changed |
| A modern client's bytes to a modern server, unchanged | Errors, as JSON-RPC with the next step in the message | Sampling, roots, logging |

A server's request for input in the middle of a call (elicitation) passes between a modern client and a modern server.
For every other pair the gateway declares no such capability to the server, so the server doesn't ask.

## Try it locally

[The local stack](../local-development.md) has a fake server of each generation, with the tools `echo`, `whoami` and `slow`:

```bash
TOKEN=$(curl -s 'localhost:9000/token?user=eva&groups=engineering')
curl localhost:8080/mcp/legacy -H "Authorization: Bearer $TOKEN" \
  -H 'MCP-Protocol-Version: 2026-07-28' -H 'Mcp-Method: tools/call' -H 'Mcp-Name: echo' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hello"},
       "_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}'
```

That is a request of the new generation to a server of the old one.

## What the log says

Every message is one log line named `mcp` with the user, the server, the method, the tool or resource, the revision, the status and the duration.
Arguments and results are content, and never logged.
