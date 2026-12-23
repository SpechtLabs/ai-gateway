---
title: Put MCP servers behind the gateway
order: 45
icon: mdi:connection
---

A coding agent that talks to the gateway for its models can reach its MCP servers the same way.
The agent sends the token it already has, the gateway checks who that is and which servers they may use, and calls the server with a credential of its own.
The client's token never reaches the server.

This guide covers what works today: servers that need no sign-in, servers with one credential that everyone shares, and servers where every person signs in as themselves.
Tool rules and the audit pages are [planned](../mcp-plan.md).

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

## Let people sign in as themselves

A server such as GitHub or Linear answers differently for every person, so a shared credential is the wrong tool.
With `auth: user` each person gives their consent once, in the browser, and the gateway calls the server with that person's token from then on.

```yaml
mcp:
  servers:
    github:
      url: "https://api.githubcopilot.com/mcp/"
      title: GitHub
      description: Issues, pull requests and code search.
      auth: user
      oauth:
        clientId: Iv1.example
        clientSecret: "gcp-sm://mcp-github"
        scopes: [repo, "read:org"]
  vault:
    active: "2026-12"
    keys:
      - { id: "2026-12", secret: "gcp-sm://mcp-vault-2026-12" }
```

Everything under `oauth` is optional.
The gateway finds the server's authorization server the way the protocol describes: it calls the server without a token and follows the `WWW-Authenticate` header and the two metadata documents.
It then acts as the first of these that works:

1. The client you registered, if `oauth.clientId` is set. Enter `<dashboard address>/auth/mcp/callback` as its redirect address.
1. Its own client metadata document at `<dashboard address>/oauth/client.json`, if the authorization server reads such documents and the dashboard has `https`.
1. A client it registers itself, if the authorization server allows dynamic registration.

What it found is pinned with the first sign-in.
A server that later names another authorization server is not followed there.

Some authorization servers delete a client that registered itself after a while.
The gateway notices that when it renews a token: it drops its registration, marks the sign-in as ended, and registers again with the next consent.
A client you entered yourself is never dropped; correct `oauth.clientId` or the secret, and the gateway uses the corrected client after a restart, also for the sign-ins people already have.

Set `oauth.resource: none` for an authorization server that refuses the `resource` parameter, as Entra ID does, and `oauth.metadataUrl` for a server that doesn't say where its authorization server is.

### What people see

Until a person has connected, their coding agent sees one tool on that server, named `connect`.
Calling it, or anything else there, returns a link to the gateway's web UI.
The page behind the link says who is signed in and asks before it sends the person on to the server.
After the consent the browser comes back to the gateway, which takes the answer only from the browser session of the person who started: a link that somebody else opens connects nothing.
A link works once and for ten minutes.

People see their servers under **Tools** in the web UI, or in a terminal:

```console
$ aigw mcp list
NAME      STATUS         ADDRESS                              TITLE
github    not connected  https://ai.example.com/mcp/github    GitHub
handbook  ready          https://ai.example.com/mcp/handbook  Engineering handbook

Connect your account with `aigw mcp connect github`.
$ aigw mcp connect github
```

`aigw mcp disconnect github` deletes the sign-in at once and asks the server to stop accepting it.
Not every authorization server has a way to hear that.
The command and the page both say whether it did, because a consent the server still lists is something only the person can remove there.

### Where the tokens are

The gateway seals every person's tokens with the keys of `mcp.vault` (XChaCha20-Poly1305, with the person, the server and the issuer bound into the seal) before they leave the process.
Redis holds the sealed copy the replicas read, and a worker copies it to Postgres within a second.
Neither store, nor the worker, has a key.
Use another key set than `sealing`: that one protects content that travels through clients, this one protects credentials.

A replica reads the token from Redis for every call and keeps none in memory, so a disconnect takes effect with the next call on every replica.
When a token is about to end, one replica asks for the next one and the others wait for it.
Authorization servers that replace the refresh token with every use end the whole sign-in if two requests use the same one, so the gateway never does.

### What is written down

Every sign-in that comes back from a server goes to the audit log as `mcp.connect`, with the person, the server and how it ended.
That includes the ones that didn't work: a person who said no, a server that refused, and a link somebody else tried to use.
A removed sign-in is `mcp.disconnect`, with whether the server was told.
The entries are on the Audit log page and under `GET /api/v1/audit`.

### Change the key

Add the new key to `mcp.vault.keys`, make it `active`, and keep the old one in the list.
Roll that out to the `serve` and the `admin` role alike, since both open what the other sealed.

The `admin` role then seals every stored sign-in with the active key: once at its start and every hour after that.
A pass that changed something logs `sealed MCP sign-ins with the active key` with `entriesByKey`, the number of sign-ins each key still seals.
Take the old key out of the list when it no longer appears there.
A sign-in that is sealed with a key you removed too early can't be opened by anyone; the person it belongs to connects again.

If Redis loses its data, the worker puts the sign-ins back from Postgres.
A sign-in that was removed stays removed.
Without the `worker` role and Postgres, a Redis that loses its data costs every person one new consent.

When a server stops accepting a sign-in, for example because the person removed the gateway in their account settings there, the page shows it as ended and the agent gets the link again.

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

The client needs the address and the token of the person's gateway sign-in.
`aigw mcp list` prints the addresses, and `aigw mcp headers` prints the header as the JSON object that clients ask a command for.
Claude Code runs that command each time it connects, so the token is always fresh:

```json
{
  "mcpServers": {
    "docs": {
      "type": "http",
      "url": "https://aigw.example.com/mcp/docs",
      "headersHelper": "aigw mcp headers"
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

[The local stack](../local-development.md) has a fake server of each generation, with the tools `echo`, `whoami` and `slow`, and a third one at `/mcp/personal` that every person signs in to on a consent page of the mock.
Open **Tools** in the web UI to connect it.
The first two need nothing:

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
