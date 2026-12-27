---
title: Add an MCP server
icon: mdi:server-plus
---

Use this guide to put an MCP server behind the gateway, so that coding agents reach it with the sign-in they already have.
The client's token never reaches the server: the gateway calls it with a credential of its own.

## Before you start

- The server's MCP address, and a credential for it if it wants one.
- A gateway configuration you can change and roll out. Servers are configuration, so a new one takes effect with a new revision.
- `store.postgres` in the configuration, unless every server has `tools: open`. Approvals of tools are kept in the database.

## Add the server

1. Add an entry under `mcp.servers`:

   ```yaml
   mcp:
     servers:
       docs:
         url: "https://mcp.docs.example.com/mcp"
         title: Documentation
         auth: service
         credential: "gcp-sm://mcp-docs-token"
   ```

2. Choose the key with care, `docs` here.
   It becomes part of the address, `https://<gateway>/mcp/docs`, and it has 1 to 16 characters of `a-z`, `0-9` and `-`.
   Keep it short: clients put it in front of every tool name, and some allow 60 characters for the two together.

3. Choose how the gateway signs in.

   | `auth` | The server gets | Guide |
   |---|---|---|
   | `none` | No credential | |
   | `service` | One credential that everyone shares | The next section |
   | `user` | The token the server gave to the person who calls | [Let people sign in to a server as themselves](sign-in.md) |
   | `signed` | A short token the gateway signs, which names the person | [Tell a server who calls](sign-in.md#tell-a-server-who-calls) |
   | `exchange` | A token of your identity provider, made out for the server | [Tell a server who calls](sign-in.md#tell-a-server-who-calls) |

## Grant the server to people

A server is open to nobody until a rule of the access policy grants it.
Add the key to a `servers` grant in `policies/access/main.sigil`, or write a rule for the people who should have it:

```sigil
when "ci" not in user.groups {
  servers(reason: everyone, names: ["docs", "github"])
}
```

A rule whose pattern already fits the key, such as `names: ["*"]`, needs no change.
[Decide who may use a server and its tools](rules.md#limit-a-server-to-groups) has more on these rules.

## Send a shared credential

With `auth: service` the gateway sends the secret as `Authorization: Bearer <secret>`.
`credential` takes a [reference](../../reference/configuration.md#rules-for-the-whole-file) to the secret, never the secret itself.

Set `header` to send it bare in another header, whatever the server expects:

```yaml
mcp:
  servers:
    docs:
      url: "https://mcp.docs.example.com/mcp"
      auth: service
      credential: "gcp-sm://mcp-docs-token"
      header: X-Api-Key
```

## Reach a server inside your network

The gateway refuses to call private, loopback and link-local addresses.
A server's address is configuration today, but it will name further addresses once it has a sign-in of its own, and those must not lead into your network.

For a server that lives there on purpose, set `private: true`:

```yaml
mcp:
  servers:
    wiki:
      url: "https://wiki.internal.example.com/mcp"
      private: true
```

## Add a server of the older transport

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

Three things differ from a server that speaks Streamable HTTP:

- The answer to a call arrives in one piece, so progress the server reports on the way doesn't reach the client.
- A server can't ask the client anything during a call.
- The address the server names for messages has to be at the server's own host, which the transport demands: the gateway posts the person's token there.

A replica holds one stream per person at such a server, or one per session for a client that has sessions, and closes a stream after ten minutes without a call.
One person has at most 16 streams at a server on one replica, and the one used longest ago closes for a new one.
A server that restarts loses its streams.
The next call opens a new one and goes through.
A call the server had already taken when its stream ended is not sent again, because the tool may have run: the client gets an error that says to look before it calls again.

## Hand the servers out with device management

`aigw login` and `aigw setup` are all a person runs: `aigw setup` writes an entry for every server the person may use.
To give a program the entry without that, put the same entry into a file your device management hands out, such as a `managed-mcp.json` for Claude Code.
`aigw mcp get` prints the addresses, and [Use MCP servers through the gateway](../use/mcp.md#add-an-entry-by-hand) shows the entry.

An entry holds the address and no token, because the gateway takes nothing but the short-lived token of the sign-in.
Kilo Code, Pi and Zed can send a header only if it stands in their file or their environment, so `aigw setup` writes no entry for them and says so.

Where one entry matters more than one per server, such as a managed image or an agent that runs without a person, use [the combined address](../use/mcp.md#use-all-servers-at-one-address) `<gateway>/mcp`.

## List the servers for clients that read a registry

The gateway lists its servers in the format of the MCP registry, at `<gateway>/v0.1/servers`.
A client that takes the address of a registry finds every server without an entry in a file: GitHub Copilot in VS Code, Visual Studio, JetBrains, Eclipse, Xcode and its CLI, through the **MCP Registry URL** of an organization or enterprise, and VS Code through the policy `McpGalleryServiceUrl`.

1. Give the client the gateway's address alone.
   It adds `/v0.1/servers` itself.

2. For GitHub Copilot, which reads a registry without signing in, open the list server by server:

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

A server appears under the gateway's host name, reversed, and its key, so `docs` at `aigw.example.com` is `com.example.aigw/docs`.
Its one address is `<gateway>/mcp/docs`, and its one version is `1.0.0`.

The list is what the caller may use.
It takes the same token as everything else, and somebody no rule grants a server to neither sees it in the list nor learns from its own address in the registry that it exists.

A registry tells a client what exists and keeps nobody out.
What keeps a server out is that no rule grants it, and for the programs themselves an allowlist in their managed settings, as [See what was called and stop it](audit.md#keep-other-servers-out-for-good) shows.

Claude Code, Codex and Cursor read no registry.
They get their entries from `aigw setup`.

Two things here follow the documentation of the clients and are worth one try with yours: that Copilot accepts entries without a date in the registry's own `_meta`, which the gateway leaves out because a server at the gateway has no day it was published, and that VS Code sends a person's token to a registry.

## Check that it worked

1. Validate the configuration:

   ```bash
   aigw config validate --config aigw.yaml
   ```

   A server that no rule grants shows as a warning:

   ```text
   warning  No rule grants the MCP server "docs" to anybody who was asked for, so they can't use it.
   ```

   The command asks the rules for a person without groups and for each group it knows.
   Name a group it doesn't know with `--group`.

2. Roll the configuration out, as [Roll out a new version](../deploy/rollout.md) describes.

3. List the servers as a signed-in person:

   ```console
   $ aigw mcp get
   NAME  STATUS  ADDRESS                          TITLE
   docs  ready   https://ai.example.com/mcp/docs  Documentation
   ```

4. Ask the server for its tools, as an admin:

   ```bash
   aigw mcp review docs --check
   ```

   A new server has no tools for anyone until somebody has read them.
   [Approve a server's tools](approve-tools.md) is the next step.

## Related

- [`mcp`](../../reference/configuration.md#mcp) lists every key of a server, with `timeout` and `description` among them.
- [Decide who may use a server and its tools](rules.md) has the rules for people and for single tools.
- [How the MCP gateway works](../../understanding/mcp-gateway.md) explains what the gateway does with a request.
- [Use MCP servers through the gateway](../use/mcp.md) is the page for the people who connect a client.
