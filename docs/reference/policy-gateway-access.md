---
title: GatewayAccess
order: 7
icon: mdi:account-key
---

A policy of the kind `GatewayAccess` gives a person model groups and groups of MCP servers.
The kind file is `policies/kinds/gateway_access.sigil`, and the example is `policies/access/main.sigil`.
[Give a group access to models](../guides/policies.md#give-a-group-access-to-models) shows how to write one.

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

| Decision | Field | Type | Meaning |
|---|---|---|---|
| `models` | `reason` | any name | Why the rule exists |
| | `groups` | list of strings | Names of model groups from `modelGroups` |
| `servers` | `reason` | any name | Why the rule exists |
| | `groups` | list of strings | Names of groups of MCP servers from `mcp.groups` |

The kind collects: every rule that applies adds its groups, and no rule takes a group away.
A person may use a model when one of their model groups contains it, and a server when one of their server groups does.

A group listed under `restrictedModelGroups` or `mcp.restrictedGroups` in the configuration is left out of wider groups.
A model of a restricted group belongs to a person only when a rule names that group, whatever pattern of another group matches the model.

## Without a rule

A person that no rule applies to gets no model, and no server of a deployment that has `mcp.groups`.
Without `mcp.groups` everyone who can sign in may use every server.
A tree without a policy of this kind gives nobody anything.

## When a rule can't be evaluated

The person gets nothing, because a rule that can't be evaluated must not open a model.
