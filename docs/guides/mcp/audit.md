---
title: See what was called and stop it
icon: mdi:clipboard-text-search-outline
---

Use this guide to find out what an agent did at an MCP server, to find servers people set up around the gateway, and to end access when something has to stop now.

## Before you start

- A sign-in with `aigw login`. People see their own calls, and the viewer and admin roles see everybody's.
- The admin role for the four switches under [Stop something now](#stop-something-now).
- `store.postgres` and a running `worker` role, which store the records of calls.

## See what was called

Every call of a tool leaves one record: who called, with which program, which tool of which server, what the gateway decided, the status and how long it took.
A call the gateway refused leaves one too, so the record answers both "what did my agent do" and "why didn't that work".

1. List the calls of a server:

   ```console
   $ aigw mcp calls github --since 7d
   AT                   SERVER  TOOL                DECISION  TOOK   WHY
   2026-12-01 09:41:03  github  delete_repository   denied    -      No administrator approved this tool.
   2026-12-01 09:40:12  github  create_issue        redacted  412ms  The arguments held something that looks like a secret (github-token). The gateway took it out, and the call went on without it.
   2026-12-01 09:12:00  github  merge_pull_request  flagged   1.84s  The rule at tool/main.sigil:6 noted it, with the reason "write_access".
   ```

   Without `--since` and `--limit` the command covers the last day and shows 50.

2. Narrow the list:

   | Flag | Shows |
   |---|---|
   | `--decision denied` | Only calls that were `allowed`, `flagged`, `redacted` or `denied` |
   | `--tool <name>` | One tool, by its exact name |
   | `--user <id>` | One person, for viewers and admins |
   | `--session <id>` | What one session did, with an ID from `aigw mcp sessions` |

The Tools page of the web UI lists the same under **Calls**, and its list of sessions links to the calls of each.

The gateway decides one of four things about a call: `allowed`, `flagged`, `redacted` or `denied`.
[MCP log and trace fields](../../reference/mcp.md#the-record-of-a-call) says what each means and lists the fields of a record.

No record has the arguments or the result of a call, only the size of the arguments and the kinds of secrets found in them.
That is on purpose: arguments carry file contents, queries and customer data, and a log of them would be a second copy of everything an agent touched.

A record reaches the list a few seconds after its call ended.
The replicas hand records to Redis, a worker stores them in Postgres, and a worker deletes them after `mcp.keepCalls`, 90 days by default.
Redis holds the last hundred thousand while no worker runs.
Handing a record over never holds a call up: when Redis is slow, the record is dropped and `aigw_mcp_call_records_dropped_total` counts it.

## Find servers that go around the gateway

Somebody who adds an MCP server to their editor by hand reaches it without the gateway, with whatever token they pasted.
The gateway doesn't see those calls.
It does see the model request, and that request names every tool the client offers the model.

Clients put the server's name into the names of its tools: Claude Code and Codex as `mcp__<server>__<tool>`, Cursor, VS Code and Gemini CLI as `mcp_<server>_<tool>`.
The gateway reads those names and hands them to the request policy as two inputs:

| Input | What it holds |
|---|---|
| `mcp.servers` | The names of the MCP servers behind the request's tools, sorted |
| `mcp.unapproved` | Those that are no server of the gateway |

1. Add a rule to the request policy, and start with `flag`:

   ```sigil
   policy gateway.request: GatewayRequest@1

   when any server in mcp.unapproved: true {
     flag(reason: mcp_not_approved, message: "This session has MCP servers that aren't approved. Remove them, or ask for them at the gateway.")
   }
   ```

   `flag` lets the request through and records the finding, so you learn how many people this concerns before anybody is refused.

2. Change it to `deny` once you know.
   A `deny` stops every model request of a session that has such a server, and the person reads the message in their client.

A name counts as a server of the gateway if it is a key of `mcp.servers`, or `aigw-` and a key, which is how `aigw setup` names its entries, or `aigw`, the name for all servers at one address.
A request can also ask the provider to connect to a server: `mcp_servers` in the Messages API, and a tool of the type `mcp` in the Responses API.
Such a server counts by its address alone.
It is approved if its address is `<gateway>/mcp/<key>` for a server that exists, or `<gateway>/mcp`, whatever it is called.
At any other address it is unapproved, also under the name of an approved one, so a provider's own connector is unapproved under any name.

Know what this rule can't do:

- The names are the client's, so somebody who calls their own server `docs` or `aigw` passes.
- With one underscore a name ends at the next one, so a server `my_notes` shows as `my`.
- OpenCode puts no `mcp` in front of its tool names, and its servers don't show at all.
- A client that loads tools only when the model searches for them sends a server's tools from the first search on, and not before.

The rule finds what people set up without a second thought.
What keeps a server out for good is an allowlist in the client's managed settings.

## Keep other servers out for good

Claude Code, GitHub Copilot and Codex read settings from a place only an administrator can write, and each has a list of the MCP servers that may load.

1. Print that list for the gateway:

   ```console
   $ aigw mcp managed-settings --client claude-code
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

   `--gateway <address>` sets the gateway's address as the programs reach it.

2. Merge the output into the settings you hand out already.
   It is the content for the file and nothing else.

   | `--client` | What it prints | Where it goes |
   |---|---|---|
   | `claude-code` | An allowlist with the gateway's address, and `allowManagedMcpServersOnly`, without which people can widen the list in their own settings | `managed-settings.json`, or the managed settings of your Claude organization |
   | `copilot` | The same allowlist | The `managed-settings.json` of your GitHub enterprise |
   | `codex` | An `mcp_servers` table with one entry per server, because Codex wants name and address to match. The names are those `aigw setup` writes: `aigw-<server>` | `requirements.toml` |

3. Hand the file out with your device management.

4. For Codex, print the table again after you add a server, because it names every one.
   The other two hold one pattern and stay as they are.

With such a list, a server that starts a program on the person's computer doesn't load either, because nothing in the list matches a command.
That is the point for most organizations, and a surprise for somebody who runs a local server today.
Add `serverCommand` entries for the ones you want to keep.

`--provide` adds the servers themselves for Claude Code, under `managedMcpServers`, so that everybody has them without running `aigw setup`.
Claude Code runs no command for the sign-in of such a server, which leaves the sign-in in the browser: it needs [`mcp.clients.signIn`](sign-in.md#let-programs-sign-in-at-the-gateway-by-themselves) and an https address, and the command says so when one is missing.

The formats are written from each program's documentation.
None of the three files was loaded into its program as a test.

## Stop something now

Four switches end access, from narrow to wide.
Each one is in effect on every replica within 2 seconds, closes the requests that are open, and is written to the audit log with your name.

| You want to stop | Command | What it does |
|---|---|---|
| One session that is stuck or runs away | `aigw mcp end <session>` | Closes what the session has open and stops accepting its ID. The client is told to start a new session, and most do so by themselves |
| One person | `aigw mcp disconnect [server] --user <id>` | Deletes their sign-in at one server, or at all of them without a server, asks each server to stop accepting it, ends what they allowed [programs](sign-in.md#let-programs-sign-in-at-the-gateway-by-themselves) to do there, and closes what they have open |
| One server | `aigw mcp disable <server> --reason "..."` | Nobody reaches the server. Sign-ins stay unless you add `--disconnect` |
| Everything | `aigw mcp off --reason "..."` | Every MCP request is refused. Models are not affected, and nobody loses a sign-in |

1. Pick the narrowest switch that ends the problem, and run its command:

   ```console
   $ aigw mcp disable linear --reason "Linear reported a breach"
   linear is off. Every replica refuses requests to it within 2 seconds and closes the open ones.
   `aigw mcp enable linear` switches it on again.
   ```

   A switch for a server or for everything needs a reason, because people read it.

2. Look at how things stand:

   ```console
   $ aigw mcp switches
   MCP is on.

   SERVER    STATE  SIGNED IN  SWITCHED
   github    on     41
   handbook  on     -
   linear    off    7          since 2026-12-23 09:30 UTC, by entra:0f6c2a: Linear reported a breach
   ```

3. Put things back with `aigw mcp enable <server>` or `aigw mcp on`.

The switches are also on the Tools page under **Stop access** for admins, and viewers see there how things stand.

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
They can connect again afterwards.
To keep them out, block them under People, which also removes their sign-ins at every server, or change the rule that grants them the server.
Blocking a user blocks their MCP requests on every replica within the two seconds it takes for inference.
The command says for each server whether it confirmed that it no longer accepts the token.
Where a server offers no way to hear that, the person's consent still stands there, and only they can remove it in their account.

Switching a server off with `--disconnect` is for when the tokens themselves are in doubt.
It deletes everyone's sign-in there, and everyone connects again once the server is on.
Without it, switching the server on puts everything back as it was.

To take one tool away from everyone, revoke its approval with `aigw mcp revoke <server> <tool>`, as [Approve a server's tools](approve-tools.md#take-a-tool-away) shows.

### If half of it fails

A switch tells the replicas through Redis first and writes the database second.
If Redis can't be reached, nothing is switched and the answer says so.
If only the database fails, the answer says that the switch is in effect and not stored.
Do it again once Postgres answers: until then, the next worker that reaches Postgres publishes what the database says, and the switch is gone within a minute.

## Check that it worked

- After a switch, `aigw mcp switches` shows it with your name and the reason, and a request to what is off gets status 503.
- After a disconnect, `aigw mcp connections <server>` no longer lists the person.
- The Audit log page, and `GET /api/v1/audit`, have an entry for every switch. [MCP log and trace fields](../../reference/mcp.md#audit-log) lists the names of the entries.

## Related

- [MCP log and trace fields](../../reference/mcp.md) lists the fields of the log line, the span and the record of a call.
- [Decide who may use a server and its tools](rules.md) covers the rules that deny and flag calls.
- [Screen requests and secrets](../policies/screening.md) covers the other rules of the request policy.
