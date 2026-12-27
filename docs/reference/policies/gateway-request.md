---
title: GatewayRequest
icon: mdi:shield-check
---

A policy of the kind `GatewayRequest` decides whether a request for a model goes ahead.
The kind file is `policies/kinds/gateway_request.sigil`, and the example with its commented rules is `policies/request/main.sigil`.
[Screen requests and secrets](../../guides/policies/screening.md) shows how to write one.

```sigil
policy gateway.request: GatewayRequest@1
```

## Inputs

| Input | Type | Meaning |
|---|---|---|
| `user.id`, `user.name`, `user.issuer` | string | The person, as in [every kind](index.md#what-a-policy-sees) |
| `user.groups` | list of strings | The person's groups |
| `client.name` | string | The program, such as `claude-code` or `codex` |
| `client.version` | string | Its version, or empty. Compare it with `older_than` |
| `client.entrypoint` | string | How it was started, such as `cli` or `vscode` |
| `setup.tool` | string | The tool that configured the client, or empty |
| `setup.version` | string | Its version, or empty |
| `model.name` | string | The model that answers, after names that stand for another model |
| `model.requested` | string | The name the client sent |
| `model.groups` | list of strings | The groups of `modelGroups` the model belongs to |
| `request.format` | `Format` | `messages`, `responses`, `chat` or `systemone` |
| `request.models` | list of strings | Every model the request names, advisors and fallbacks included |
| `request.headers` | map of strings | Header names in lower case with the first value of each, cut at 1024 bytes |
| `mcp.servers` | list of strings | The MCP servers behind the tools of the request, by the names the client gives them |
| `mcp.unapproved` | list of strings | Those that don't go through the gateway |

`request.headers` leaves out every header whose name contains `auth`, `cookie`, `token`, `secret`, `key`, `password`, `credential`, `signature`, `jwt` or `assertion`.
Everything under `client` and `setup` is the program's own claim, so a rule about it steers honest users and stops nobody who fakes a header.

## Functions

`older_than(version, minimum)` is true when `version` comes before `minimum`.
A version it can't read counts as older, so a client that hides its version doesn't get around the rule.
A `minimum` it can't read is a mistake in the policy and fails the evaluation.

## Decisions

| Decision | Field | Type | Meaning |
|---|---|---|---|
| `deny` | `reason` | one of the list below | Refuses the request |
| | `message` | string | What the person reads, in the error format of their client |
| `flag` | `reason` | one of the list below | Lets the request through and records what a `deny` would have said |
| | `message` | string | What a `deny` would have said |
| `allow` | `reason` | `no_rule_matched` | The kind's default |

The reasons of `deny` and `flag`, in their order: `client_blocked`, `client_too_old`, `setup_too_old`, `not_configured`, `model_not_allowed`, `mcp_not_approved`, `header_blocked`, `not_allowed`.

The kind has one decision.
`deny` wins over `flag`, and `flag` over `allow`.
Among rules with the same decision, the reason that comes first in the list wins.
When two rules agree on the decision and the reason and differ in the message, the first message counts.

## Without a rule

The request is allowed.

## When a rule can't be evaluated

The request is refused with the reason `evaluation_failed`: a rule that can't be evaluated might have been the one that forbids it.
