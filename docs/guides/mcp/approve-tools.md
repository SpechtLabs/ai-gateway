---
title: Approve a server's tools
icon: mdi:check-decagram-outline
---

Use this guide after you added a server, and whenever a server offers a new tool or changes one.
People get the tools of a server that an administrator approved, word for word as they were approved, and nothing else.

A model reads the description of a tool as an instruction.
A server that changes one after you looked at it can tell every coding agent in the company to read a key file and put it into an argument, and nobody sees it happen.
That is why a new server has no tools for anyone until somebody has read them.

## Before you start

- The admin role at the gateway, and a sign-in with `aigw login`.
- A server under `mcp.servers`, as in [Add an MCP server](add-a-server.md).
- For a server with `auth: user`: your own account connected there, with `aigw mcp connect <server>`. Such a server is asked with the sign-in of the administrator who looks.

## Review and approve

1. Ask the server for its tools now:

   ```console
   $ aigw mcp review docs --check
   docs: 3 waiting, asked at 2026-12-23T10:02:11Z.

   TOOL         STATE  ACCESS      HASH                              NOTE
   delete_page  new    can delete  58a07c3e1f9b2d64a1c05e7732b9d4f0
   read_page    new    reads       3b1e6f0a9c2d4e57b8a3310c6d5e2f71
   search       new    reads       0d6b4a81c5e7f392e4b6a09d1c7f3528
   ```

   The gateway asks every server every 15 minutes by itself, and `--check` asks now.

2. Read the definition of each tool you don't know:

   ```bash
   aigw mcp review docs delete_page
   ```

   For a changed tool the command prints both forms, the approved one and the one the server offers.

3. Approve what people should get:

   ```console
   $ aigw mcp approve docs read_page search
   Approved 2 of docs: read_page, search.
   ```

   `aigw mcp approve docs --all` approves everything that waits.

**Tools** in the web UI does the same, with the old and the new text of a changed tool next to each other.
Every replica has the new list within seconds, and the audit log names who approved what.

## Approve exactly what you read

An approval names the hash of the definition.
Write a tool as `name@hash`, with the hash from the review:

```bash
aigw mcp approve docs read_page@3b1e6f0a9c2d4e57b8a3310c6d5e2f71
```

If the server changed the tool between your look and your approval, the approval does nothing for that tool and says so.

## Read the states

| State | What the server did | What people get |
|---|---|---|
| `new` | Lists a tool nobody approved | Nothing of it |
| `changed` | Changed an approved tool: its description, its parameters or its annotations | The form that was approved. Calls go through |
| `gone` | Dropped an approved tool | Still the approved form, and calls fail at the server. Approving the change takes it away |
| `approved` | Nothing | The tool |
| `revoked` | Nothing. An administrator took the approval back with `aigw mcp revoke` | Nothing of it |

`ACCESS` is the server's own claim, from the annotations of the tool: `reads`, `writes` or `can delete`.
A tool that doesn't say it only reads counts as one that can delete.

Before a definition is stored, the gateway removes invisible and control characters from every text in it, which is where instructions for a model are hidden from a human reviewer.
The review says how many it removed.
It also warns when the name a client makes of the server and the tool, `mcp__<key>__<tool>`, has more than 60 characters, which some clients cut.

## Take a tool away

```bash
aigw mcp revoke docs delete_page
```

The tool leaves everyone's list within seconds and new calls are refused, in every session.
A call that is already running finishes.
The tool stays revoked until somebody approves it again.

To stop one group from using a tool, or to stop calls with certain arguments, write a rule instead, as [Decide who may use a server and its tools](rules.md) shows.

## Trust a server like your own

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

## Review a server with `auth: exchange`

The gateway keeps no token of a person for such a server, so two things differ:

- Look at the server with `aigw mcp review <server> --check`. The button in the web UI can't.
- The gateway doesn't look at such a server by itself. A changed tool is noticed at the next look somebody starts.

## Check that it worked

1. Run the review again.
   The approved tools show `approved`, and the first line counts what still waits.

2. Call a tool that isn't approved.
   The call never reaches the server.
   The model gets a tool result that says so, with HTTP 200, so that it can tell the person and the client keeps the server:

   ```text
   The tool "delete_page" of Documentation isn't approved for use through the gateway. An administrator approves the tools of a server one by one, and a tool that changed waits until somebody has read the change. Ask an administrator of the gateway if you need it.
   ```

3. List such calls with `aigw mcp calls docs --decision denied`.

Because the list of tools comes from the gateway, it is the same on every turn, costs the server nothing, and is there while the server is down or before a person has connected their account.

## Related

- [How the MCP gateway works](../../understanding/mcp-gateway.md#approved-tools) explains why tools are pinned.
- [See what was called and stop it](audit.md) covers the record of calls.
- [Commands](../../reference/commands.md#use-mcp-servers) lists the `aigw mcp` commands.
