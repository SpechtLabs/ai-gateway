---
title: GatewayAccess
icon: mdi:account-key
---

A policy of the kind `GatewayAccess` gives a person models and MCP servers.
The kind file is `policies/kinds/gateway_access.sigil`, and the example is `policies/access/main.sigil`.
[Grant models and MCP servers](../../guides/policies/access.md) shows how to write one.

```sigil
policy gateway.access: GatewayAccess@1
```

## Inputs

| Input | Type | Meaning |
|---|---|---|
| `user.id` | string | The person or machine as `issuer:claim` |
| `user.name` | string | The sign-in name in lower case, empty for a machine |
| `user.issuer` | string | The `name` of the issuer in `auth.issuers` |
| `user.groups` | list of strings | The person's groups |

The policy sees no model and no server.
The gateway evaluates it once per request.

## Decisions

| Decision | Field | Type | Default | Meaning |
|---|---|---|---|---|
| `models` | `reason` | any name | | Why the rule exists |
| | `names` | list of strings | | Names of models from `models`, or patterns over them |
| | `except` | list of strings | empty | Names or patterns this grant leaves out |
| `servers` | `reason` | any name | | Why the rule exists |
| | `names` | list of strings | | Keys of MCP servers from `mcp.servers`, or patterns over them |
| | `except` | list of strings | empty | Keys or patterns this grant leaves out |

In a pattern, `*` stands for any run of characters, `?` for one character, and `[abc]` for one of the characters listed.
A pattern covers the whole name.

The kind collects: every rule that applies adds its grant, and no rule takes one away.
A person may use a model or a server when a grant of theirs names it in `names` and doesn't name it in `except`.
`except` belongs to its own grant only, so what one rule leaves out another rule can still grant.

A model that is granted under a name that a rule of the kind `GatewayModel` answers with another model is checked under the model behind the name.

## Without a rule

A person that no rule applies to gets no model and no MCP server.
A tree without a policy of this kind gives nobody anything.

## What `aigw config validate` reports

| Finding | Level |
|---|---|
| A name or pattern that is malformed | Problem, exit code 1 |
| A name or pattern that fits no model, or no MCP server, of the configuration | Warning |
| An MCP server that no rule grants to anybody the command asked for | Warning |

## When a rule can't be evaluated

The person gets nothing, because a rule that can't be evaluated must not open a model.
