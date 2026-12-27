---
title: MCP log and trace fields
icon: mdi:clipboard-text-outline
---

What the gateway writes down about a request to an MCP server: log lines, one span, the record of a tool call and the entries of the audit log.
Arguments and results of a call are content, and are in none of them.

## Log lines

Every message of a signed-in client is one log line named `mcp`, and the line carries the trace ID of its span.

| Field | Value |
|---|---|
| `user` | The ID of the person |
| `server` | The key of the server. Empty for a list at the combined address `/mcp` |
| `combined` | `true` for a request to the combined address. Absent otherwise |
| `method` | The method, such as `tools/call` |
| `name` | The tool or resource the message names, or empty |
| `revision` | The revision of the protocol the client spoke |
| `status` | The HTTP status of the answer |
| `duration` | The time from the arrival of the request to the end of the answer |

Other lines:

| Message | Level | Fields | Written when |
|---|---|---|---|
| `mcp tool rule` | info | `user`, `server`, `tool`, `decision`, `reason`, `rule` | A rule of the kind `GatewayTool` denied or flagged a call |
| `mcp tool secret` | info | `user`, `server`, `tool`, `detector`, `fingerprint`, `decision`, `reason`, `enforced` | The arguments of a call held a secret. One line per secret |
| `mcp connect` | info | `user`, `server`, `result` | A sign-in at a server came back from its authorization server |
| `mcp request ended by an administrator` | info | `user`, `server`, `session`, `open` | A switch closed a request that was under way |
| `a sign-in of an MCP client was refused` | info | `client`, `reason` | A program the gateway doesn't know asked to sign in |
| `sealed MCP sign-ins with the active key` | info | `sealed`, `unreadable`, `entriesByKey` | The `admin` role sealed stored sign-ins with the active vault key |
| `token refused` | warn | `problem`, `cause` | A request came with a token the gateway doesn't accept |
| `the record of an MCP tool call is lost` | error | `lost`, `why` | A record didn't reach Redis |
| `the policy about tools failed` | error | `server`, `tool`, `error` | A rule of `GatewayTool` couldn't be evaluated |
| `the policy about secrets failed` | error | `server`, `error` | A rule of `SecretFinding` couldn't be evaluated for an argument |

## Span

Every message of a signed-in client is one span.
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

A tool that fails inside a good answer, with `isError`, is no failed span, because the span goes by the status alone.

## The record of a call

Every call of a tool leaves one record, also a call the gateway refused.
`aigw mcp calls --output json` and the Tools page of the web UI show the records.

| Field | Value |
|---|---|
| `id` | The ID of the call |
| `at` | When the call arrived |
| `user`, `userName` | The ID of the person who called, and their sign-in name |
| `client`, `clientVersion` | The program that called, as far as its headers say |
| `session` | The session of a client of an older revision of the protocol. Revision 2026-07-28 has none |
| `revision` | The revision of the protocol the client spoke |
| `server`, `tool` | The key of the server and the name of the tool. At the combined address, the server and the tool that were called |
| `decision` | One of the four decisions below |
| `reason` | The code of the rule or check that decided. Empty for a call nothing objected to |
| `rule` | The file and line of the rule. Empty when no rule decided |
| `why` | The decision in a sentence, as the `WHY` column of `aigw mcp calls` prints it |
| `secrets` | The kinds of secrets found in the arguments |
| `status` | The HTTP status the client got. A call the gateway refuses has 200, because the refusal is a tool result |
| `durationMillis` | How long the call took, up to the end of its answer |
| `argumentBytes` | The size of the arguments |

### Decisions

| Decision | What happened |
|---|---|
| `allowed` | The call went to the server as it came |
| `flagged` | The call went on, and a rule wanted it noted, or its arguments held a secret that was let through |
| `redacted` | The call went on without a secret that was in its arguments |
| `denied` | The call never reached the server: the tool isn't approved, a rule denies it, the limit is used up, or its arguments held a secret |

### Reasons

A rule of the kind [`GatewayTool`](policies/gateway-tool.md#decisions) or [`SecretFinding`](policies/secret-finding.md#decisions) gives its own reason.
The gateway's own checks give these:

| Reason | Decision | Meaning |
|---|---|---|
| `not_approved` | `denied` | No administrator approved the tool |
| `rate_limited` | `denied` | The person is over `callsPerMinute` for the server |
| `no_such_tool` | `denied` | At the combined address: no server of the person has the tool |
| `server_off` | `denied` | At the combined address: an administrator switched the tool's server off |
| `secret_found` | `flagged`, `redacted` | The arguments held a secret that the rules let through or took out |
| `evaluation_failed` | `denied` | A rule couldn't be evaluated |

Records are kept for `mcp.keepCalls`, 90 days by default.

## Audit log

The entries are on the Audit log page and under `GET /api/v1/audit`.

| Action | Written when |
|---|---|
| `mcp.connect` | A sign-in came back from a server, with the person, the server and how it ended. That includes a person who said no, a server that refused, and a link somebody else tried to use |
| `mcp.disconnect` | A person removed their sign-in at a server, with whether the server was told |
| `mcp.user.disconnect` | An administrator cut a person off |
| `mcp.tools.approve` | Tools of a server were approved. The tools are among the details |
| `mcp.tools.revoke` | An approval was taken back |
| `mcp.client.allow` | A person allowed a program that signs in by itself |
| `mcp.client.revoke` | A program's access was taken away again |
| `mcp.session.end` | An administrator ended a session |
| `mcp.server.disable`, `mcp.server.enable` | An administrator switched a server off or on |
| `mcp.off`, `mcp.on` | An administrator switched MCP off or on for everyone |

## Claims of a signed token

A server with `auth: signed` gets a new JWT with every call, signed with ES256.
The keys are at `<gateway>/.well-known/jwks.json`.

| Claim | What it says |
|---|---|
| `iss` | The gateway's address, `server.publicURL` |
| `sub` | The person, as `issuer:user`, which is how the gateway names people everywhere |
| `aud` | The server's `url`, or `signed.audience` |
| `exp`, `iat`, `nbf` | Five minutes of validity, with a minute of tolerance for the server's clock at the start |
| `jti` | A number of its own for every token |
| `name` | The sign-in name, if the identity provider gave one |
| `groups` | The person's groups, with `signed.groups: true`. At most 200 |

## See also

- [Metrics and settings](metrics-and-settings.md#metrics-of-serve) lists the `aigw_mcp_*` metrics.
- [`mcp`](configuration.md#mcp) lists the configuration keys.
- [See what was called and stop it](../guides/mcp/audit.md) shows how to read the records.
