---
title: GatewayTool
order: 7
icon: mdi:tools
---

A policy of the kind `GatewayTool` decides whether a person sees and calls a tool of an MCP server.
The kind file is `policies/kinds/gateway_tool.sigil`, and the example is `policies/tool/main.sigil`.
[Write rules for tools](../guides/mcp-servers.md#write-rules-for-tools) explains the inputs at length and has examples.

```sigil
policy gateway.tool: GatewayTool@1
```

The gateway evaluates the policy for every tool of a list, and again for every call.

## Inputs

| Input | Type | Meaning |
|---|---|---|
| `user.id`, `user.name`, `user.issuer` | string | The person, as in [every kind](policies.md#what-a-policy-sees) |
| `user.groups` | list of strings | The person's groups |
| `client.name`, `client.version`, `client.entrypoint` | string | The program that asks. Its own claim |
| `server.name` | string | The key of the server under `mcp.servers` |
| `server.groups` | list of strings | The groups of `mcp.groups` the server belongs to |
| `server.auth` | string | `none`, `service`, `user`, `signed` or `exchange`, as configured |
| `tool.name` | string | The name of the tool at its server, without the server in front |
| `tool.read_only` | bool | The server says the tool changes nothing |
| `tool.destructive` | bool | The server says the tool can delete or overwrite |
| `tool.idempotent` | bool | The server says a second call does no more than the first |
| `tool.open_world` | bool | The server says the tool reaches beyond itself |
| `call.arguments` | map of strings | The top-level arguments of the call as text, each cut at 4096 bytes. Empty for a list |
| `call.listing` | bool | `true` while a list is filtered, `false` for a call |

## Functions

`older_than(version, minimum)` works as in [`GatewayRequest`](policy-gateway-request.md#functions).

## Decisions

| Decision | Field | Type | Meaning |
|---|---|---|---|
| `deny` | `reason` | one of the list below | Leaves the tool out of a list and refuses a call |
| | `message` | string | What the person and the model read |
| `flag` | `reason` | one of the list below | Lets the call through and records what a `deny` would have said |
| | `message` | string | What a `deny` would have said |
| `allow` | `reason` | `no_rule_matched` | The kind's default |

The reasons of `deny` and `flag`, in their order: `client_too_old`, `server_not_allowed`, `tool_not_allowed`, `argument_not_allowed`, `destructive`, `write_access`, `open_world`, `not_allowed`.

The kind has one decision.
`deny` wins over `flag`, and `flag` over `allow`.
Among rules with the same decision, the reason that comes first in the list wins.

## Without a rule

The tool is listed and the call is allowed.

## When a rule can't be evaluated

The tool stays hidden and the call is refused.
