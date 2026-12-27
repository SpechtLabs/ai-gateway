---
title: GatewayBudget
order: 7
icon: mdi:cash-lock
---

A policy of the kind `GatewayBudget` gives a person another limit in a budget than its default.
The kind file is `policies/kinds/gateway_budget.sigil`, and the example is `policies/budget/main.sigil`.
[Give a group a higher budget](../guides/policies.md#give-a-group-a-higher-budget) shows how to write one.

```sigil
policy gateway.budget: GatewayBudget@1
```

The name of a budget, its window, the models it counts and its `default` stay under [`budgets`](configuration.md#budgets) in the configuration.

## Inputs

| Input | Type | Meaning |
|---|---|---|
| `user.id` | string | The person or machine as `issuer:claim` |
| `user.name` | string | The sign-in name in lower case, empty for a machine |
| `user.issuer` | string | The `name` of the issuer in `auth.issuers` |
| `user.groups` | list of strings | The person's groups |

## Decisions

| Decision | Field | Type | Meaning |
|---|---|---|---|
| `limit` | `reason` | any name | Why the person has this limit |
| | `budget` | string | The `name` of a budget from the configuration |
| | `dollars` | int | The limit in whole US dollars |
| `unlimited` | `reason` | any name | Why the budget doesn't count for the person |
| | `budget` | string | The `name` of a budget from the configuration |

The kind collects every rule that applies.
For each budget the highest `limit` wins, and `unlimited` wins over every limit.
`dollars: 0` closes the models of the budget for the person, unless another rule gives them more.
A row of the [limits file](configuration.md#budgets) for the person wins over every rule, whether it is higher or lower.

## Without a rule

The budget's `default` applies.
A budget without a `default` applies only to the people a rule names.
A tree without a policy of this kind leaves everyone at the defaults.

## When a rule can't be evaluated

The person has no limits from rules, so the defaults of the configuration apply.
A rule that can't be evaluated must not raise a limit.
