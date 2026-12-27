---
title: GatewayModel
order: 7
icon: mdi:routes
---

A policy of the kind `GatewayModel` says where a model runs, which model answers for a name, and what has to be proven about data.
The kind file is `policies/kinds/gateway_model.sigil`, and the example is `policies/models/main.sigil`.
The guide has a section for each decision: [route](../guides/policies.md#route-a-model-family-with-failover-and-a-quota-share), [serve](../guides/policies.md#publish-a-short-name-or-retire-a-model) and [require](../guides/policies.md#require-zero-retention-or-residency).

```sigil
policy gateway.models: GatewayModel@1
```

## Inputs

| Input | Type | Meaning |
|---|---|---|
| `user.id`, `user.name`, `user.issuer` | string | The person, as in [every kind](policies.md#what-a-policy-sees) |
| `user.groups` | list of strings | The person's groups |
| `model.name` | string | The model the rules are asked about. After a `serve` it is the name that answers |
| `model.requested` | string | The name the client sent |
| `model.groups` | list of strings | The groups of `modelGroups` that `model.name` belongs to |

## Types

| Type | Field | Type | Meaning |
|---|---|---|---|
| `Step` | `upstream` | string | The name of an upstream from `upstreams` |
| | `until` | optional int | The share of the upstream's quota, in percent, up to which new sessions start there. Without it the upstream's `quota.newSessionsUntil` applies. It does nothing at an upstream without `quota` |
| `Retention` | | enum | `none`, `efs` or `standard` |

A policy builds a step as a value: `Step(upstream: "bedrock", until: 80)`.

## Decisions

| Decision | Field | Type | Default | Meaning |
|---|---|---|---|---|
| `route` | `reason` | any name | | Why the model runs there |
| | `via` | list of `Step` | | The upstreams in the order of failover |
| | `retention` | `Retention` | `standard` | The most a provider of this route may keep |
| `serve` | `reason` | any name | | Why the name stands for another model |
| | `as` | string | | The name of the model that answers |
| `require` | `reason` | any name | | Why the requirement exists |
| | `retention` | `Retention` | `standard` | The most a provider may keep |
| | `residency` | string | `""` | Where data has to stay, such as `"eu"`. Only upstreams with the same `residency` qualify. Empty means anywhere |
| | `allow` | list of strings | `[]` | Request fields and tool types you have checked to work with zero data retention. Patterns such as `web_search_*` work |

The kind collects every rule that applies, and the gateway reads the result in three parts.

### One route or one serve

Exactly one `route` or `serve` may answer a model for a person.
Inside a `match` block the first arm that fits wins, so one block never gives two.
Two rules outside one block that answer the same model in different ways are an error, and the request is refused with a message that names both rules.
Rules that say the same, the same upstreams in the same order with the same `until` and `retention`, or the same `as`, count as one.

### Chains of names

After a `serve`, the gateway asks the policy again with `model.name` set to the new name, until a rule answers with `route` or no rule applies.
A chain has at most four names: the one the client sent and three that stand for it.
A request whose chain is longer, or comes back to a name, is refused with status 503 and the code `policy_unavailable`, and the log lists the names.
`aigw config validate` reports a `serve` that ends in a name `models` doesn't have.
`aigw config validate` reports a loop and a chain of more than four names as errors, for every name it can start from: the names under `models` and the names their chains pass through.
A loop among names that no `models` entry leads to is not found, and is refused at request time.

A name that a `serve` answers works without an entry under `models`, and is then in no list.
With an entry under `models` it is listed like a model, with `alias_of` in `/v1/models` and `/model/info`.

Access, price and budget are those of the model that answers.
A session keeps the model it started with, so a `serve` that changes applies to the next session.
The answer carries the name the client sent, and the trace and the usage event carry both.

### Requirements add up

Every `require` that applies counts, next to the `retention` of the route.
The strictest retention wins: `none` before `efs` before `standard`.
Every `residency` named has to hold, and the lists under `allow` are joined.

With `retention: none` an upstream qualifies only while the provider's own API confirms that it stores nothing.
No upstream can prove `efs` yet, so such a rule refuses every request it applies to.

## Without a rule

A model that no `route` answers runs nowhere, and the request is refused with status 503 and the code `no_provider`.
`aigw config validate` warns about such a model.
A tree without a policy of this kind routes no model.

## When a rule can't be evaluated

The request is refused, because the rule that can't be evaluated might have been the one that keeps data out of a provider.
