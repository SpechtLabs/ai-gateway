---
title: Put MCP servers behind the gateway
order: 45
icon: mdi:connection
---

A coding agent that talks to the gateway for its models can reach its MCP servers the same way.
The agent sends the token it already has, the gateway checks who that is and which servers they may use, and calls the server with a credential of its own.
The client's token never reaches the server.

This guide adds a server, approves its tools, and sets who may use it and with which sign-in.
It then covers rules for single tools, the clients, the call log, and the switches that stop a session, a person or a server.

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

### Servers of the older transport

A server from before 2025 may speak "HTTP with SSE": a client opens a stream, the server names a second address on it, and messages go there while every answer comes back on the stream.
Its address usually ends in `/sse`.
Set `transport: sse` for such a server:

```yaml
mcp:
  servers:
    legacy-wiki:
      url: "https://wiki.example.com/sse"
      transport: sse
```

Clients don't notice.
They speak Streamable HTTP to the gateway, in whichever revision they have, and the gateway keeps the stream.

A replica holds one stream per person at such a server, or one per session for a client that has sessions, and closes a stream after ten minutes without a call.
One person has at most 16 streams at a server on one replica, and the one used longest ago closes for a new one.
A server that restarts loses its streams. The next call opens a new one and goes through.
A call the server had already taken when its stream ended is not sent again, because the tool may have run: the client gets an error that says to look before it calls again.

Three things differ from a server that speaks Streamable HTTP.
The answer to a call arrives in one piece, so progress the server reports on the way doesn't reach the client.
A server can't ask the client anything during a call.
And the address the server names for messages has to be at the server's own host, which the transport demands: the gateway posts the person's token there.

## Approve its tools

A model reads the description of a tool as an instruction.
A server that changes one after you looked at it can tell every coding agent in the company to read a key file and put it into an argument, and nobody sees it happen.
So people get the tools of a server that an administrator approved, word for word as they were approved, and nothing else.
A new server has no tools for anyone until somebody has read them.

```console
$ aigw mcp review docs --check
docs: 3 waiting, asked at 2026-12-23T10:02:11Z.

TOOL         STATE  ACCESS      HASH              NOTE
delete_page  new    can delete  58a07c3e1f9b2d64
read_page    new    reads       3b1e6f0a9c2d4e57
search       new    reads       0d6b4a81c5e7f392

$ aigw mcp review docs delete_page
$ aigw mcp approve docs read_page search
Approved 2 of docs: read_page, search.
```

**Tools** in the web UI does the same, with the old and the new text of a changed tool next to each other.
Every replica has the new list within seconds, and the audit log names who approved what.

The gateway asks every server for its tools every 15 minutes, and `--check` asks now.
A server with `auth: user` is asked with the sign-in of the administrator who looks, so connect your own account first.
What it finds is a state per tool:

| State | What the server did | What people get |
|---|---|---|
| `new` | Lists a tool nobody approved | Nothing of it |
| `changed` | Changed an approved tool: its description, its parameters or its annotations | The form that was approved. Calls go through |
| `gone` | Dropped an approved tool | Still the approved form, and calls fail at the server. Approving the change takes it away |
| `approved` | Nothing | The tool |
| `revoked` | Nothing. An administrator took the approval back with `aigw mcp revoke` | Nothing of it |

An approval names the hash of the definition you read.
If the server changes the tool between your look and your approval, the approval does nothing for that tool and says so.

A call of a tool that isn't approved never reaches the server.
The model gets a tool result that says so, with HTTP 200, so that it can tell the person and the client keeps the server.
Because the list comes from the gateway, it is the same on every turn, costs the server nothing, and is there while the server is down or before a person has connected their account.

Before a definition is stored, the gateway removes invisible and control characters from every text in it, which is where instructions for a model are hidden from a human reviewer.
The review says how many it removed.
It also warns when the name a client makes of the server and the tool, `mcp__<key>__<tool>`, has more than 60 characters, which some clients cut.

For a server you trust like your own, set `tools: open`:

```yaml
mcp:
  servers:
    handbook:
      url: "https://mcp.handbook.example.com/mcp"
      tools: open
```

People then get whatever the server lists at the moment.
Rules still apply to every call, but they know only the tool's name, and count it as one that can delete and that reaches beyond its server.
Pinned tools need the database, where approvals are kept.
A gateway without one accepts only `tools: open`.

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
The switches are `mcp.off`, `mcp.on`, `mcp.server.disable`, `mcp.server.enable`, `mcp.session.end` and, for a person an administrator cut off, `mcp.user.disconnect`.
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

## Tell a server who calls

A server of your own often needs to know who calls, and nobody should have to sign in for that a second time.
Two kinds of `auth` do it without a consent page and without the gateway keeping a token of the person's.
Which one fits depends on what the server can check.

| | `signed` | `exchange` |
|---|---|---|
| The server gets | A token the gateway signs, valid for five minutes | A token of your identity provider, made out for the server |
| The server trusts | The gateway's public keys | The identity provider, as it does already |
| Works for a program that [signed in at the gateway](#programs-that-sign-in-by-themselves) | Yes | No: it has no token of the identity provider |
| You configure | Nothing at the identity provider | A client for the gateway there, allowed to exchange |

### A token the gateway signs

```yaml
mcp:
  servers:
    wiki:
      url: https://wiki.example.com/mcp
      auth: signed
      signed:
        groups: true
```

Every call carries a new JWT as `Authorization: Bearer`, signed with ES256.

| Claim | What it says |
|---|---|
| `iss` | The gateway's address, `server.publicURL` |
| `sub` | The person, as `issuer:user`, which is how the gateway names people everywhere |
| `aud` | The server's `url`, or `signed.audience` |
| `exp`, `iat`, `nbf` | Five minutes of validity, with a minute of tolerance for the server's clock at the start |
| `jti` | A number of its own for every token |
| `name` | The sign-in name, if the identity provider gave one |
| `groups` | The person's groups, with `signed.groups: true`. At most 200 |

The server checks the signature against the keys at `<gateway>/.well-known/jwks.json`, which is a JSON Web Key Set and needs no sign-in.
It has to check `iss` and `aud` too: a token for another server of yours is signed with the same keys.

You configure no key, and there is none to rotate.
Every replica makes its own key pair when it starts and keeps the private half in memory.
It publishes the public half through Redis, so that whichever replica a server asks hands out the keys of all of them.
A replica replaces its key once a day.
A server has to load the keys again when a token names a key it doesn't know, which libraries for JWTs do by themselves.

While Redis is away, a replica hands out its own key and the others it saw last.
A Redis that comes back empty has every key again within ten seconds, which is how often a replica says which key it signs with.
Until then a server may refuse the tokens of a replica whose key it can't find, and the call fails with the server's 401.
A replica that starts during that time signs with a key the others can't hand out, so a server may refuse its tokens until Redis is back.

### A token exchanged for the person's own

```yaml
mcp:
  servers:
    wiki:
      url: https://wiki.example.com/mcp
      auth: exchange
      exchange:
        tokenUrl: https://sso.example.com/oauth2/token
        clientId: ai-gateway
        clientSecret: gcp-sm://mcp-exchange
        audience: https://wiki.example.com
```

The gateway sends the token the person's client came with to the authorization server and gets one for the server back.
That is [OAuth 2.0 Token Exchange](https://www.rfc-editor.org/rfc/rfc8693), with the person's token as the subject token.
The person is not asked, and whether they get a token is the authorization server's decision.

A replica keeps the token it got in memory until a minute before it ends, per person and server, and asks again when the person signs in anew.
Nothing of it is written to Redis or the database.

For Microsoft Entra ID, use its [on-behalf-of flow](https://learn.microsoft.com/entra/identity-platform/v2-oauth2-on-behalf-of-flow):

```yaml
      exchange:
        flow: on-behalf-of
        tokenUrl: https://login.microsoftonline.com/<tenant>/oauth2/v2.0/token
        clientId: <the gateway's app>
        clientAssertion: gcp-id://api://AzureADTokenExchange
        scope: api://<the server's app>/.default
```

`clientAssertion` proves that the gateway is that app without a secret: here with the identity of the gateway's Google service account, which the app has to trust as a federated credential.
`clientSecret` takes a [reference](../reference/configuration.md#rules-for-the-whole-file) to a secret where nothing else works.
The app needs the server's permission granted, with consent given by an administrator, because nobody is there to consent.
The token people come with has to be one for the gateway's app, which is the case when `aigw login` asks for an access token.

Three things follow from the gateway keeping no token of the person:

- A program that [signed in at the gateway](#programs-that-sign-in-by-themselves) can't use such a server, and neither can the web UI, because neither carries a token of the identity provider. The answer says so.
- For [pinned tools](#approve-its-tools), look at the server with `aigw mcp review <server> --check`. The button in the web UI can't.
- The gateway doesn't look at such a server by itself. A changed tool is noticed at the next look somebody starts.

No test of ours has run this against Entra ID or another real authorization server, only against the fake one of [the local stack](#try-it-locally).

## Decide who may use it

Without `mcp.groups`, everyone who can sign in may use every server.
With groups, servers are grouped in the configuration, as models are, and a rule of the access policy gives a group to people:

```yaml
mcp:
  groups:
    common: [docs, "git*"]
    production: [deploy]
  restrictedGroups: [production]
```

```sigil
policy gateway.access: GatewayAccess@1

when "ci" not in user.groups {
  servers(reason: everyone, groups: ["common"])
}

when "sre" in user.groups {
  servers(reason: on_call, groups: ["production"])
}
```

Every rule that applies adds its groups, and a person without a rule gets no server.
A group under `restrictedGroups` is left out of wider groups, so a pattern such as `*` in `common` doesn't hand out `deploy`, and only a rule that names `production` does.
[Give a group MCP servers](policies.md#give-a-group-mcp-servers) has the rest.

For a server with `auth: exchange`, a rule can also name another audience for the token of some people, such as the group `sre`.
That is a policy of the kind `GatewayServerRoute`, described under [Give a group another token audience at an MCP server](policies.md#give-a-group-another-token-audience-at-an-mcp-server).

A person who may not use a server gets the same answer as for a server that doesn't exist.
Blocking a user blocks their MCP requests on every replica within the two seconds it takes for inference.

## Write rules for tools

Groups decide who may use a server.
A [Sigil](https://github.com/spechtlabs/sigil) policy of the kind `GatewayTool` decides about every single tool of it: who sees it, who may call it, and with which arguments.
It lies in the tree of [`policies`](../reference/policies.md), in the repository's example as `policies/tool/main.sigil`.

A policy is evaluated for every tool of a list, and again for every call.
A tool that a rule denies for a list is left out of it, so a person doesn't see what they can't call.
A denied call is answered with the rule's `message`, which the person and the model both read.

| Input | Type | Meaning |
|---|---|---|
| `user.id`, `user.issuer`, `user.groups` | string, string, list | The person, as for request policies |
| `client.name`, `client.version`, `client.entrypoint` | string | The program that asks. All of it is the program's own claim |
| `server.name` | string | The key of the server under `mcp.servers` |
| `server.groups` | list | The groups of `mcp.groups` the server belongs to |
| `server.auth` | string | `none`, `service`, `user`, `signed` or `exchange`, as configured |
| `tool.name` | string | The name of the tool at its server, without the server in front |
| `tool.read_only` | bool | The server says the tool changes nothing |
| `tool.destructive` | bool | The server says the tool can delete or overwrite |
| `tool.idempotent` | bool | The server says a second call does no more than the first |
| `tool.open_world` | bool | The server says the tool reaches beyond itself, such as a web search |
| `call.arguments` | map of strings | The top-level arguments of the call as text. Empty for a list |
| `call.listing` | bool | `true` while a list is filtered, `false` for a call |

The four booleans of `tool` come from the annotations the server gave the tool when it was approved.
A tool without annotations counts as the protocol has it: it may change things, delete, and reach beyond its server, so `destructive` and `open_world` are `true` unless the server says otherwise or says that the tool only reads.
They are the server's own claims: a rule that relies on `tool.read_only` trusts the server to tell the truth, and an approval is the moment to check it.
For a server with `tools: open`, a list isn't filtered, and a call is judged as that of a tool without annotations.

The arguments of every call are also searched for secrets, as prompts are, because they are on their way to a third party.
With `secrets.mode: enforce` the [policy for secrets](../reference/configuration.md#secrets-telemetry-and-policies) decides: `block` refuses the call, and `redact` sends the server a placeholder in place of the secret.

`call.arguments` holds strings as they are, and numbers and booleans as text, such as `"7"` and `"true"`.
Objects, lists and nulls are left out, and a value longer than 4096 bytes is cut off there.
An argument that is missing reads as `""`; `call.arguments has "base"` tells a missing one from an empty one.

The decisions are `deny` and `flag`, each with a `reason` and a `message`, and `allow`.
Without a matching rule a tool is allowed.
`flag` lets the call through and records what a `deny` would have said.
When several rules match, a `deny` wins over a `flag`, and among the same decision the reason that comes first in this list wins: `client_too_old`, `server_not_allowed`, `tool_not_allowed`, `argument_not_allowed`, `destructive`, `write_access`, `open_world`, `not_allowed`.
The file `policies/kinds/gateway_tool.sigil` in the repository has all of this in one place, for your editor and for review.

The first example keeps tools that delete or overwrite away from contractors, in lists and in calls, and records every write to Jira without refusing it:

```sigil
policy gateway.tool: GatewayTool@1

let contractor = "contractors" in user.groups

when contractor and tool.destructive {
  deny(reason: tool_not_allowed, message: "Contractors can't run tools that delete or overwrite.")
}

when server.name == "jira" and not tool.read_only and not call.listing {
  flag(reason: write_access, message: "A write to Jira.")
}
```

The second one looks at an argument.
A list has no arguments, so the tool stays visible and only the call to `main` is refused:

```sigil
policy gateway.tool: GatewayTool@1

when server.name == "github" and tool.name == "merge_pull_request" and call.arguments["base"] == "main" {
  deny(reason: argument_not_allowed, message: "Merging to main goes through the merge queue.")
}
```

A rule that compares an argument with `!=` matches every list as well, because the argument reads as `""` there.
Add `and not call.listing` to such a rule, or the tool disappears for everyone.

Write a case for each rule in a `main_test.yaml` next to the policy, and run both commands before you publish it:

```bash
aigw policy check policies
aigw policy test policies
```

`aigw policy eval --policy gateway.tool --input call.json policies` shows which conditions led to a decision.
The input is a JSON object with the keys of the table, such as `{"server": {"name": "github"}, "tool": {"name": "merge_pull_request"}, "call": {"arguments": {"base": "main"}}}`.

The example policy in `policies/tool/main.sigil` allows every tool and flags the calls of tools that are marked as destructive.

## Limit how often tools are called

A model in a loop calls a tool as fast as the server answers.
Behind a shared credential the server sees all of that as one caller, and its own limit then hits everybody.

```yaml
mcp:
  callsPerMinute: 120
  servers:
    search:
      url: https://search.example.com/mcp
      callsPerMinute: 20
    docs:
      url: https://docs-mcp.example.com/mcp
      callsPerMinute: 0
```

The limit is per person and server, counted in Redis across all replicas, in minutes of the clock.
`mcp.callsPerMinute` is for every server that doesn't say, a server's own number replaces it, and 0 means no limit.
Without either, nothing is limited.

A call over the limit doesn't reach the server.
The model gets a tool result that says so and how many seconds to wait, with HTTP 200, so the client keeps the server and the model can do something else in the meantime.
The call is in [the log](#see-what-was-called) as denied, with the reason `rate_limited`.

Lists, resources and prompts don't count, only calls of tools.
A call a rule refuses counts, because the limit is asked first.

If Redis is away, calls aren't counted and go through.
A limit protects a server from too many calls, and losing it for a while is better than losing every tool.

## Find servers that go around the gateway

Somebody who adds an MCP server to their editor by hand reaches it without the gateway, with whatever token they pasted.
The gateway doesn't see those calls.
It does see the model request, and that request names every tool the client offers the model.

Clients put the server's name into the names of its tools: Claude Code and Codex as `mcp__<server>__<tool>`, Cursor, VS Code and Gemini CLI as `mcp_<server>_<tool>`.
The gateway reads those names and hands them to the request policy as `mcp`:

| Input | What it holds |
|---|---|
| `mcp.servers` | The names of the MCP servers behind the request's tools, sorted |
| `mcp.unapproved` | Those that are no server of the gateway |

A name counts as a server of the gateway if it is a key of `mcp.servers`, or `aigw-` and a key, which is how `aigw setup` names its entries, or `aigw`, the name for [all servers at one address](#all-servers-at-one-address).
A server the provider connects to counts by its address alone, so a provider's own connector is unapproved under any name.

```sigil
policy gateway.request: GatewayRequest@1

when any server in mcp.unapproved: true {
  flag(reason: mcp_not_approved, message: "This session has MCP servers that aren't approved. Remove them, or ask for them at the gateway.")
}
```

Start with `flag`.
It lets the request through and writes the finding down, so you learn how many people this concerns before anybody is refused.
A `deny` stops every model request of a session that has such a server, and the person reads the message in their client.

A request can also ask the provider to connect to a server: `mcp_servers` in the Messages API, and a tool of the type `mcp` in the Responses API.
Such a server counts as approved if its address is `<gateway>/mcp/<key>` for a server that exists, or `<gateway>/mcp`, whatever it is called.
At any other address it is unapproved, also under the name of an approved one.

Know what this rule can't do.
The names are the client's, so somebody who calls their own server `docs` or `aigw` passes.
With one underscore a name ends at the next one, so a server `my_notes` shows as `my`.
OpenCode puts no `mcp` in front of its tool names, and its servers don't show at all.
A client that loads tools only when the model searches for them sends a server's tools from the first search on, and not before.
The rule finds what people set up without a second thought.
What keeps a server out for good is an allowlist in the client's managed settings.

### Keep them out for good

Claude Code, GitHub Copilot and Codex read settings from a place only an administrator can write, and each has a list of the MCP servers that may load.
`aigw mcp managed-settings` prints that list for the gateway, for your device management to hand out:

```bash
aigw mcp managed-settings --client claude-code
```

```json
{
  "allowedMcpServers": [
    {
      "serverUrl": "https://aigw.example.com/mcp/*"
    },
    {
      "serverUrl": "https://aigw.example.com/mcp"
    }
  ],
  "allowManagedMcpServersOnly": true
}
```

| `--client` | What it prints | Where it goes |
|---|---|---|
| `claude-code` | An allowlist with the gateway's address, and `allowManagedMcpServersOnly`, without which people can widen the list in their own settings | `managed-settings.json`, or the managed settings of your Claude organization |
| `copilot` | The same allowlist | The `managed-settings.json` of your GitHub enterprise |
| `codex` | An `mcp_servers` table with one entry per server, because Codex wants name and address to match. The names are those `aigw setup` writes: `aigw-<server>` | `requirements.toml` |

The output is the content for the file and nothing else, so merge it into what you hand out already.

With such a list, a server that starts a program on the person's computer doesn't load either, because nothing in the list matches a command.
That is the point for most organizations, and a surprise for somebody who runs a local server today.
Add `serverCommand` entries for the ones you want to keep.

Codex's table names every server, so print it again after you add one.
The other two hold one pattern and stay as they are.

`--provide` adds the servers themselves for Claude Code, under `managedMcpServers`, so that everybody has them without running `aigw setup`.
Claude Code runs no command for the sign-in of such a server, which leaves the sign-in in the browser: it needs [`mcp.clients.signIn`](#programs-that-sign-in-by-themselves) and an https address, and the command says so when one is missing.

The formats are written from each program's documentation.
None of the three files was loaded into its program as a test.

## Connect a client

`aigw login` and `aigw setup` are all a person runs.
`aigw setup` writes an entry for every server the person may use into Claude Code, Codex and OpenCode, named `aigw-<server>`, and removes the entry of a server that left their list on the next run.
[What setup writes](../getting-started/connect-a-client.md#mcp-servers) shows the entries of each program.

An entry holds the address and no token.
The program asks `aigw` for the header whenever it connects: `aigw mcp headers` prints it as the JSON object that Claude Code's `headersHelper` and Codex's `http_headers_helper` ask a command for, and OpenCode sends the token of the `identities` entry that runs `aigw token`.
This is the entry for Claude Code:

```json
{
  "mcpServers": {
    "aigw-docs": {
      "type": "http",
      "url": "https://aigw.example.com/mcp/docs",
      "headersHelper": "/path/to/aigw mcp headers"
    }
  }
}
```

To connect a program by hand, or through device management, put the same entry into `~/.claude.json` or a `managed-mcp.json`; `aigw mcp list` prints the addresses.
A helper in a project's `.mcp.json` runs without the credentials of the person, and `Bearer ${ANTHROPIC_AUTH_TOKEN}` in `headers` is sent empty, because Claude Code blanks its own credential variables there.

Kilo Code, Pi and Zed can send a header only if it stands in their file or their environment.
The gateway takes nothing but the short-lived token of the sign-in, so `aigw setup` writes no entry for them and says so.

### All servers at one address

`<gateway>/mcp`, without a server behind it, is every server a person may use as one.
Its list of tools holds the tools of all of them, each named `<server>_<tool>`, in the order of the servers' keys.
A call goes to the server in the name, and is checked, written down and stopped like a call at the server's own address.
A call of a tool that no server of the person has is in [the log](#see-what-was-called) as denied, with the reason `no_such_tool`, or `server_off` if an administrator switched the tool's server off.

```json
{
  "mcpServers": {
    "aigw": {
      "type": "http",
      "url": "https://aigw.example.com/mcp",
      "headersHelper": "/path/to/aigw mcp headers"
    }
  }
}
```

One entry is less to hand out, and a server you add later shows up without anybody changing a file.
`aigw setup` still writes one entry per server, because that is what works best in a client: the client shows which server a tool belongs to, a person can switch one server off, and a server's failure takes down only its own tools.
Use the combined address where one entry matters more than that, such as a managed image or an agent that runs without a person.

It differs from a server's own address in these ways:

- It has tools and nothing else. For resources and prompts, connect to the server.
- A server that doesn't answer within ten seconds is missing from that list, and nothing says so. Servers with approved tools aren't asked and are always there.
- A server you haven't connected shows one tool, `<server>_connect`, whose description says how to connect.
- A notification from the client, such as a cancellation, reaches no server, because nothing in it says which one it is for. The call ends when the client closes the request.
- It takes the token of the gateway's sign-in only. A program that [signs in by itself](#programs-that-sign-in-by-themselves) gets a token for one server, and nothing hands out one for all.
- Some clients cut a tool's name at 64 characters together with the name of the entry. A key has 16 at most, which leaves the tool about 40.

### Two tools in place of all

A client that writes every tool definition into the model's context pays for all of them on every turn, and with many servers the list crowds out the conversation.
For such a client, add `?tools=search` to the combined address:

```json
{
  "mcpServers": {
    "aigw": {
      "type": "http",
      "url": "https://aigw.example.com/mcp?tools=search",
      "headersHelper": "/path/to/aigw mcp headers"
    }
  }
}
```

The list of tools then holds two, whatever the number of servers:

| Tool | Arguments | What it does |
|---|---|---|
| `search_tools` | `query`, and `limit` from 1 to 25, 8 if left out | Returns the tools that match the words of the query, the best first, each with its name `<server>_<tool>`, its description and its input schema |
| `call_tool` | `name`, `arguments` | Calls a tool by a name that `search_tools` returned |

The model searches first and calls second, and the gateway tells it so when the client connects.
A search looks through the same tools the list at the plain address holds: your servers only, approved tools only, and no server that is switched off.
A call through `call_tool` is a call at the combined address in every respect.
It is checked against the same rules, counted against the same limit, and [the log](#see-what-was-called) names the server and the tool that were called, not `call_tool`.
A search calls no tool of a server, so it is in no log of calls and counts against no limit.

The search is by keywords, not by meaning.
It reads the name, the title and the description of a tool and the names and descriptions of its parameters, and ranks a word in the name highest.
`create issue` finds a tool named `create_issue` or `createIssue`, and `repo` finds `repository`, but `ticket` doesn't find `issue`.
It needs no model, and every replica gives the same answer.

Don't use the mode with Claude Code, Codex, Cursor or VS Code.
They keep tool definitions out of the context by themselves and search them on their own, and two tools in front would hide the real ones from that search.
Use it for a client that loads every definition, such as an agent you build on a model's API, and when a person has more servers than fit comfortably into the context.
With a handful of tools the plain address is better: the model sees them at once and saves a search.

It differs from the plain combined address in these ways:

- Every call takes the model two steps the first time, and the client shows `call_tool` where it would show the tool's name. A permission a person grants in the client is for `call_tool`, so for every tool behind it.
- A server whose tools aren't approved is asked for its list on every search, where the plain address asks it once per list. Approve the tools of large servers, and a search asks nobody.
- Any other value of `tools` is refused with HTTP 400, so that a misspelled address doesn't hand the client every tool.

### Clients that read a registry

The gateway lists its servers in the format of the MCP registry, at `<gateway>/v0.1/servers`.
A client that takes the address of a registry finds every server without an entry in a file: GitHub Copilot in VS Code, Visual Studio, JetBrains, Eclipse, Xcode and its CLI, through the **MCP Registry URL** of an organization or enterprise, and VS Code through the policy `McpGalleryServiceUrl`.
Give them the gateway's address alone. They add `/v0.1/servers` themselves.

A server appears under the gateway's host name, reversed, and its key, so `docs` at `aigw.example.com` is `com.example.aigw/docs`.
Its one address is `<gateway>/mcp/docs`, and its one version is `1.0.0`.

The list is what the caller may use.
It takes the same token as everything else, and somebody whose groups don't include a server neither sees it in the list nor learns from its own address in the registry that it exists.

GitHub Copilot reads a registry without signing in.
For it you can open the list, server by server:

```yaml
mcp:
  registry:
    anonymous: true
  servers:
    docs:
      url: https://docs-mcp.example.com/mcp
      listed: public
```

Whoever can reach the gateway then reads the name, the title and the description of `docs`, and of no other server.
Using it still takes a sign-in.
The gateway refuses to start with one of the two settings and not the other, because either alone does nothing.

A registry tells a client what exists and keeps nobody out.
What keeps a server out is that it isn't in your access groups, and for the programs themselves an allowlist in their managed settings.

Claude Code, Codex and Cursor read no registry.
They get their entries from `aigw setup`.

Two things here follow the documentation of the clients and are worth one try with yours: that Copilot accepts entries without a date in the registry's own `_meta`, which the gateway leaves out because a server at the gateway has no day it was published, and that VS Code sends a person's token to a registry.

### Programs that sign in by themselves

Some programs can't run a helper, and some people don't have `aigw`.
For them the gateway can do what an MCP server of the open internet does: answer the program's first request with where to sign in, ask the person in the browser, and hand the program a token.
The program needs nothing but the server's address, `<gateway>/mcp/<server>`.
This is off until you turn it on, and it needs `store.postgres`:

```yaml
mcp:
  clients:
    signIn: true
```

A program then goes through these steps, all of them part of the MCP specification:

1. It sends a request without a token, and the gateway answers `401` with the address of a document that names the gateway as the place to sign in.
2. It opens the browser at the gateway. A person who is not signed in to the web UI signs in at the identity provider first.
3. The gateway's own page says which program asks, which server it wants, where the answer goes and how long a yes lasts. The person allows it or doesn't.
4. The program gets a token that works at this one server, as this one person, for an hour, and a second one to renew it with.

Everything else stays as it is for a program with the helper.
Access groups, approved tools, policies, the person's own sign-in at the server, the record of calls and the four switches under [Stop something now](#stop-something-now) apply to the person, whichever way their program signed in.
The token is of no use for models, for the web UI or at another server.

#### Which programs may ask

A program has to be one the gateway can tell apart, because the page that asks the person names it.
There are three ways, and the page says which one applies:

| How the gateway knows it | What it takes | What the page says |
|---|---|---|
| You entered it under `mcp.clients.known` | Its `id`, a `name` and the addresses it may be answered at | "An administrator of this gateway added it." |
| It publishes a document about itself and uses the document's `https` address as its ID | Nothing. On unless `mcp.clients.documents` is `false` | "It describes itself at `<host>`, and the gateway read that page." |
| It registered itself | `mcp.clients.registration.enabled: true` | A warning that nobody checked its name |

Newer programs publish such a document, VS Code among them.
Gemini CLI and older programs register themselves, which is why registration exists and why it is off by default: a program that registers itself picks its own name.
The gateway therefore only lets it be answered on the person's own computer, at `localhost` or `127.0.0.1`, or at an address you listed under `mcp.clients.registration.redirects`.

The gateway never sends a browser to an address a program didn't register.
A request from a program it doesn't know, or with such an address, ends on a page of the gateway that says so, and the program hears nothing.

```yaml
mcp:
  clients:
    signIn: true
    keep: 168h
    known:
      - id: acme-editor
        name: Acme Editor
        redirects: ["http://127.0.0.1/callback", "acme-editor://oauth"]
    registration:
      enabled: true
```

The port of an address on the person's own computer doesn't count, because such programs listen on another one at every start.
Every other address has to match what the program sends letter for letter.

#### How long a yes lasts

`mcp.clients.keep` says when a program has to ask again.
Without it that is 30 days where the identity provider sends its users by SCIM, and 12 hours where it doesn't.
The difference is what the gateway can know: with SCIM it hears that somebody left or changed groups, and without it only a new sign-in tells.

Whatever the time, the gateway checks at every renewal, once an hour, that the person is neither blocked nor deactivated and may still use the server, and it checks a block on every single request.

People see what they allowed under **Tools**, **Programs**, and with `aigw mcp programs`, and remove one there or with `aigw mcp forget <id>`.
What the program holds stops working within seconds.
Admins do the same on a person's page, and the audit log has both the yes and the removal.
`aigw mcp disconnect --user <id>` removes all of a person's programs at once, or the ones for one server.

#### What the gateway keeps

The gateway signs nothing and holds no key for this.
A token is a random string, and the gateway keeps only its SHA-256 digest: the hourly token in Redis, the one for renewals in Postgres.
Somebody who reads either store can't use what they find.

A token for renewals works once.
The gateway gives a new one with every renewal, and takes the old one for 60 seconds more, so that two windows of one program that renew at the same moment both go on.
After that an old one means it was copied, and the gateway ends everything the person allowed with that answer.

If Redis is away, a replica goes on taking the tokens it has seen in the last 5 minutes, and answers `503` to the others.
If Postgres is away, renewals answer `503`, and no program is told to sign in again.

#### Why it is off by default

The flow follows the MCP authorization specification and is [conformance-tested](../reference/compatibility.md#mcp).
It is off by default so that an entry from `aigw setup` keeps using its helper: a program that is offered a sign-in with a `401` may prefer it.
Turn it on when you have programs that have no helper, and try each of them once.

## What the gateway does with a request

It speaks two generations of the protocol to clients and to servers, and translates between them.

Revision `2026-07-28` has no sessions.
A client sends its revision with every request, and any replica answers.
Claude Code, OpenCode, Goose and Devin speak it.

The older revisions open with `initialize` and name a session in every request after it.
The gateway's session ID holds the revision and the time, tied to the person and the server by a digest, so every replica can check it and no replica owns a session.
An ID is good for 24 hours, after which the client gets a 404 and starts a new session by itself.

Towards the server the gateway asks once which revision it speaks.
For an older server it opens a session per person, or per session of a client that has sessions, and opens a new one if the server has forgotten it, without the client noticing.
A person whose clients can show different things has a session for each kind, because a server learns at the start of a session what the client can show.

That session is the one piece of state MCP leaves at the gateway, and the replicas share it.
The replica that opens a session puts the server's session ID into Redis, and the others take it from there, so a server that remembers something within a session sees one session for a client, whichever replica a request reaches.
Two replicas that open one at the same moment agree on the first, and the other closes its own.
The copy is kept for an hour after the last call.
It holds the server's session ID and what the server said about itself, under a digest of the person, and opens nothing alone: every request still carries the credential or the person's token.

If Redis is away, a replica opens a session of its own and the calls go on.
A server with something to remember then sees one session per replica until Redis is back.
The streams of [the older transport](#servers-of-the-older-transport) can't be shared, because a stream is a connection of one replica.

| Passed on | Answered by the gateway | Not offered |
|---|---|---|
| Tools, resources, prompts, completions | `server/discover`, `initialize`, `ping` | A server's own notices that a list changed |
| Progress, on the stream of the call | Comment lines every 20 seconds while a stream is silent | Notices about resources and prompts |
| | [The notice that your tools changed](#when-your-tools-change) | |
| A modern client's bytes to a modern server, unchanged | Errors, as JSON-RPC with the next step in the message | Sampling, roots, logging |
| A server's questions for the person, in every pairing of revisions | A server's `ping` | |

### When your tools change

The tools a person gets can change without the server changing anything.
They sign in at a server or lose the sign-in, an administrator approves tools or takes them back, or somebody switches a server off or on.
The gateway knows of each of these, and tells the clients that wait for it, so that their list is right within about a second and not when its lifetime ends.

A client of the older revisions waits with a `GET` at the address of its session.
A modern client sends `subscriptions/listen` and asks for `toolsListChanged`.
Both get `notifications/tools/list_changed`, and ask for the list again.
The gateway announces `listChanged` for tools, so a client knows it can wait.
At [the combined address](#all-servers-at-one-address) a client hears of every server.

The news travels through Redis from the replica where the change happened to the one that holds the stream.
It is a hint and no more.
A client that missed it, because Redis was away or its stream had just closed, asks again when the lifetime of its list ends, as a client without a stream does.

A stream stays open for 15 minutes, with a comment line every 20 seconds.
Then the gateway closes it and the client opens the next one, which shows that its token still counts.
A replica that shuts down closes its streams at once, and tells a modern client that it did so on purpose.
One person can hold 16 streams on a replica, and the one after that is answered with 429.
A burst of changes within 200 milliseconds is one notice.

What a server says about its own lists is not passed on.
A server that adds a tool while it runs is seen when the list is asked for again, and for [pinned tools](#approve-its-tools) when an administrator has approved the new one.

### When a server asks the person something

A server may need something in the middle of a call: a confirmation, a field it has no value for, or the person opening a link.
The protocol calls that elicitation, and the two generations do it in opposite ways.
The modern revision answers the call with a result that says what is needed, and the client sends the call again with the answer.
The older revisions keep the call open, send the client a request on its stream, and get the answer in a request of the client's, which a load balancer may give to another replica.

The gateway converts between them, so a server can ask whichever client calls it.

| Client | Server | What the gateway does |
|---|---|---|
| Modern | Modern | Nothing. The server's state travels through the client |
| Older | Modern | Puts the questions on the client's stream, waits for the answers and sends the call again itself |
| Older | Older | Passes the question on under an ID of its own, so the answer finds the call from any replica and from the combined address |
| Modern | Older | Parks the call: the client gets the question as a result, and the replica that got the call keeps it open. The client's next request, on any replica, hands the answer over and waits for what the server does next |

A link to open, which revision `2025-11-25` reports as error `-32042`, becomes a result that asks for input for a modern client.

A server only asks what the client can show.
The gateway tells it what the client said about itself, forms or links or both, and nothing more.
A server at [the older transport](#servers-of-the-older-transport) is told that nobody can be asked.

The answers travel through Redis under a digest of the person and a random value of the call, and are gone after five minutes.
Somebody else's request doesn't arrive at them, and an answer no call waits for isn't kept.
A person has five minutes to answer.
After that the call ends with an error that says so, and the server is told that nobody waits anymore.

A parked call counts as a request under way: [a stop](#stop-something-now) ends it within seconds, and a replica holds 1,024 of them at most.
If the replica that holds one goes away, the client's next request hears within half a minute that the call is lost, and the model can call the tool again.

The question itself is not checked by [the rules for tools](#write-rules-for-tools), and neither it nor the answer is written down.
The call it belongs to is in [the log](#see-what-was-called) like every call, and so is each request of a modern client that continues a parked one.

## Try it locally

[The local stack](../local-development.md) has a fake server of each generation, with the tools `echo`, `whoami` and `slow`, and a third one at `/mcp/personal` that every person signs in to on a consent page of the mock.
Open **Tools** in the web UI to connect it.
`legacy` has `tools: open`, so it works at once.
The tools of `modern` and `personal` wait for an approval, under **Tools** or with `aigw mcp approve modern --all`.

```bash
TOKEN=$(curl -s 'localhost:9000/token?user=eva&groups=engineering')
curl localhost:8080/mcp/legacy -H "Authorization: Bearer $TOKEN" \
  -H 'MCP-Protocol-Version: 2026-07-28' -H 'Mcp-Method: tools/call' -H 'Mcp-Name: echo' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hello"},
       "_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}'
```

That is a request of the new generation to a server of the old one.

Two more are told who calls without anybody signing in there.
`signed` lets a request in only if its token verifies against the gateway's public keys, and `exchanged` only with a token the mock gave in exchange for yours.
Call `whoami` at `/mcp/signed` to see the token the gateway signed for you.

## See what was called

Every call of a tool leaves one record: who called, with which program, which tool of which server, what the gateway decided, the status and how long it took.
A call the gateway refused leaves one too, so the record answers both "what did my agent do" and "why didn't that work".

The gateway decides one of four things about a call.

| Decision | What happened |
|---|---|
| `allowed` | The call went to the server as it came |
| `flagged` | The call went on, and a rule wanted it noted, or its arguments held a secret while `secrets.mode` is `observe` |
| `redacted` | The call went on without a secret that was in its arguments |
| `denied` | The call never reached the server: the tool isn't approved, a rule denies it, or its arguments held a secret |

The Tools page of the web UI lists them under **Calls**, and so does the command line.

```console
$ aigw mcp calls github --since 7d
AT                   SERVER  TOOL                DECISION  TOOK   WHY
2026-12-01 09:41:03  github  delete_repository   denied    -      No administrator approved this tool.
2026-12-01 09:40:12  github  create_issue        redacted  412ms  The arguments held something that looks like a secret (github-token). The gateway took it out, and the call went on without it.
2026-12-01 09:12:00  github  merge_pull_request  flagged   1.84s  The rule at tool/main.sigil:6 noted it, with the reason "write_access".
```

People see their own calls.
The viewer and admin roles see everybody's, and one person's with `--user`.
`--decision denied` and `--tool` narrow the list.
`--session` shows what one session did, with an ID from `aigw mcp sessions`, and the list of sessions in the web UI links to the same.

No record has the arguments or the result of a call, only the size of the arguments and the kinds of secrets found in them.
That is on purpose: arguments carry file contents, queries and customer data, and a log of them would be a second copy of everything an agent touched.

A record reaches the list a few seconds after its call ended.
The replicas hand records to Redis, a worker stores them in Postgres, and a worker deletes them after `mcp.keepCalls`, 90 days by default.
Redis holds the last hundred thousand while no worker runs.
Handing a record over never holds a call up: when Redis is slow, the record is dropped and `aigw_mcp_call_records_dropped_total` counts it.

## Stop something now

Four switches end access, from narrow to wide.
Each one is in effect on every replica within 2 seconds, closes the requests that are open, and is written to the audit log with your name.
They are on the Tools page under **Stop access** for admins, and viewers see there how things stand.

| You want to stop | Command | What it does |
|---|---|---|
| One session that is stuck or runs away | `aigw mcp end <session>` | Closes what the session has open and stops accepting its ID. The client is told to start a new session, and most do so by themselves |
| One person | `aigw mcp disconnect [server] --user <id>` | Deletes their sign-in at one server, or at all of them without a server, asks each server to stop accepting it, ends what they allowed [programs](#programs-that-sign-in-by-themselves) to do there, and closes what they have open |
| One server | `aigw mcp disable <server> --reason "..."` | Nobody reaches the server. Sign-ins stay unless you add `--disconnect` |
| Everything | `aigw mcp off --reason "..."` | Every MCP request is refused. Models are not affected, and nobody loses a sign-in |

`aigw mcp enable <server>` and `aigw mcp on` put things back, and `aigw mcp switches` shows what is off, since when, by whom and why.

```console
$ aigw mcp disable linear --reason "Linear reported a breach"
linear is off. Every replica refuses requests to it within 2 seconds and closes the open ones.
`aigw mcp enable linear` switches it on again.
$ aigw mcp switches
MCP is on.

SERVER    STATE  SIGNED IN  SWITCHED
github    on     41
handbook  on     -
linear    off    7          since 2026-12-23 09:30 UTC, by entra:0f6c2a: Linear reported a breach
```

A switch for a server or for everything needs a reason, because people read it.
A request for something that is off gets status 503 with the reason in its answer, and the Tools page shows it next to the server.
The status is neither 401 nor 404 on purpose: those make a client ask the person to sign in again or open a new session, and neither would help.
A stream that was open ends with an answer that says an administrator ended it.

### Which switch for which case

Ending a session keeps nobody out.
It is for the agent that calls the same tool in a loop: the session ends, the person keeps their sign-in, and their client starts over.
Only clients of an MCP revision before 2026-07-28 have sessions, and `aigw mcp sessions` lists the ones that called a tool in the last 24 hours.
Clients of the newest revision send every request on its own, so there is nothing to end: disconnect the person.

Disconnecting a person takes their token away, which is what you want for a stolen laptop.
A program on that laptop that signed in by itself loses its tokens too, and the audit entry names it.
They can connect again afterwards, so to keep them out, block them under People, which also removes their sign-ins at every server, or take the server out of their groups.
The command says for each server whether it confirmed that it no longer accepts the token.
Where a server offers no way to hear that, the person's consent still stands there, and only they can remove it in their account.

Switching a server off with `--disconnect` is for when the tokens themselves are in doubt.
It deletes everyone's sign-in there, and everyone connects again once the server is on.
Without it, switching the server on puts everything back as it was.

### If half of it fails

A switch tells the replicas through Redis first and writes the database second.
If Redis can't be reached, nothing is switched and the answer says so.
If only the database fails, the answer says that the switch is in effect and not stored.
Do it again once Postgres answers: until then, the next worker that reaches Postgres publishes what the database says, and the switch is gone within a minute.

## What the log says

Every message is one log line named `mcp` with the user, the server, the method, the tool or resource, the revision, the status and the duration.
Arguments and results are content, and never logged.

## What a trace says

Every message of a signed-in client is one span, and the log line carries its trace ID.
The span is the root of its trace, because a trace ID a client sends is not taken over.
It is named after the method and the tool, as in `tools/call echo`, and lasts from the arrival of the request to the last byte of the answer.

| Attribute | Value |
|---|---|
| `mcp.method.name` | The method, such as `tools/call` |
| `mcp.protocol.version` | The revision the client spoke |
| `gen_ai.tool.name`, `gen_ai.operation.name` | The tool as the server names it and `execute_tool`, on a tool call only |
| `http.response.status_code` | The status of the answer |
| `error.type` | The status once more, from 400 on. The span then counts as failed |
| `aigw.user` | Who asked |
| `aigw.mcp.server` | The server that was asked. Empty for a list at the combined address |
| `aigw.mcp.combined` | `true` for a request to `/mcp` |
| `aigw.mcp.ended` | `true` if an administrator ended the request while it was under way |

Arguments and results are in no span.
A tool that fails inside a good answer, with `isError`, is no failed span, because the span goes by the status alone.
