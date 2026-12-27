---
title: SecretFinding
icon: mdi:key-alert
---

A policy of the kind `SecretFinding` decides what happens to one secret that the gateway found in a prompt or in the arguments of a tool call.
The kind file is `policies/kinds/secret_finding.sigil`, and the example with its commented rules is `policies/secrets/main.sigil`.
[Screen requests and secrets](../../guides/policies/screening.md) shows how to write one.

```sigil
policy gateway.secrets: SecretFinding@1
```

The rules only count with `secrets.mode: enforce`.
With `flag`, the default, every finding is recorded and nothing changes.

## Inputs

| Input | Type | Meaning |
|---|---|---|
| `user.id`, `user.name`, `user.issuer` | string | The person, as in [every kind](index.md#what-a-policy-sees) |
| `user.groups` | list of strings | The person's groups |
| `client.name`, `client.version`, `client.entrypoint` | string | The program that asks. Its own claim |
| `model.name`, `model.requested` | string | The model that answers, and the name the client sent |
| `model.groups` | list of strings | The groups of `modelGroups` the model belongs to |
| `finding.detector` | string | The kind of secret, such as `aws-key` |
| `finding.fingerprint` | string | The same whenever the same secret turns up, so a rule can allow one value that is known to be harmless |
| `finding.field` | string | Where in the request it is, such as `messages` or `system` |

The policy never sees the secret.

## Functions

`older_than(version, minimum)` works as in [`GatewayRequest`](gateway-request.md#functions).

## Decisions

| Decision | Field | Type | Meaning |
|---|---|---|---|
| `block` | `reason` | `high_risk` or `not_allowed` | Refuses the request |
| | `message` | string | What the person reads |
| `allow` | `reason` | `known_safe` or `not_a_secret` | Leaves the request as it is |
| `flag` | `reason` | `secret_found` or `under_review` | Lets the request through unchanged and records the finding |
| `redact` | `reason` | `secret_found` | Sends a placeholder in place of the secret |

The kind has one decision per finding.
`block` wins over `allow`, `allow` over `flag`, and `flag` over `redact`.
Among rules with the same decision, the reason that comes first wins.

## Without a rule

The finding is flagged with the reason `secret_found`.

## When a rule can't be evaluated

The request is blocked with the reason `evaluation_failed`.
