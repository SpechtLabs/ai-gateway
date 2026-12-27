---
title: GatewayServerRoute
order: 7
icon: mdi:server-security
---

A policy of the kind `GatewayServerRoute` states how the gateway signs in to an MCP server for a person, and can name another audience for the token of a server with `auth: exchange`.
The kind file is `policies/kinds/gateway_server_route.sigil`, and the example is `policies/server/main.sigil`.
[Give a group another token audience at an MCP server](../guides/policies.md#give-a-group-another-token-audience-at-an-mcp-server) shows how to write one.

```sigil
policy gateway.server: GatewayServerRoute@1
```

Who may use a server is a question for [`GatewayAccess`](policy-gateway-access.md), and what a person may do with a single tool is one for [`GatewayTool`](policy-gateway-tool.md).

## Inputs

| Input | Type | Meaning |
|---|---|---|
| `user.id`, `user.name`, `user.issuer` | string | The person, as in [every kind](policies.md#what-a-policy-sees) |
| `user.groups` | list of strings | The person's groups |
| `server.name` | string | The key of the server under `mcp.servers` |
| `server.groups` | list of strings | The groups of `mcp.groups` the server belongs to |
| `server.auth` | string | The configured way to sign in: `none`, `service`, `user`, `signed` or `exchange` |

## Decisions

| Decision | Field | Type | Default | Meaning |
|---|---|---|---|---|
| `via` | `reason` | any name | | Why this person gets another sign-in |
| | `auth` | string | | The value of `mcp.servers.<key>.auth` of the server. A rule can only name the way the server is configured for, because the gateway has no other credentials for it |
| | `audience` | string | `""` | Who the token is for. Only for a server with `auth: exchange`. Empty keeps the configured one |
| `configured` | `reason` | `no_rule_matched` | | The kind's default. A policy doesn't write it |

The kind has one decision per server and person.
Two rules that apply to the same server and person have to agree, and two that disagree are a conflict.

A rule that names another `auth` than the server has, or an audience for a server without `auth: exchange`, refuses the call for the people it applies to.
`aigw config validate` reports such a rule.

## Without a rule

The `auth` setting of the server applies to everyone, as the configuration has it.
A tree without a policy of this kind behaves the same.

## When a rule can't be evaluated

The call is refused, because the rule that can't be evaluated might have been the one that keeps a person's token away from a server.
A conflict between two rules is such a case.
