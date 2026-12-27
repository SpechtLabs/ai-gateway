---
title: Give a group a higher budget
icon: mdi:cash-lock
---

Use this guide to give a group, a single person or a pipeline another limit than the default of a budget, or to take a budget off them.
The windows and the defaults stay in the configuration, and a rule of the kind `GatewayBudget` changes the limit of some people.

## Before you start

- A policy tree, as in [Lay out the policy tree](layout.md).
- The budgets under `budgets` in the configuration:

  ```yaml
  budgets:
    - name: session
      window: { type: session, duration: 5h }
      default: 25
    - name: weekly
      window: { type: fixed, every: week, start: monday, timezone: Europe/Berlin }
      default: 150
    - name: pipelines                      # no default: only for the ones a rule names
      window: { type: fixed, every: month, timezone: Europe/Berlin }
  ```

## Raise the limit of a group

1. Open the budget policy.
   This is `policies/budget/main.sigil` of the example tree without its comments:

   ```sigil
   policy gateway.budget: GatewayBudget@1

   when "engineering" in user.groups {
     limit(reason: engineering_plan, budget: "weekly", dollars: 600)
   }

   when "ci" in user.groups {
     unlimited(reason: pipelines_have_a_monthly_budget, budget: "session")
     unlimited(reason: pipelines_have_a_monthly_budget, budget: "weekly")
   }

   when user.id == "github-actions:example-org/code-review" {
     limit(reason: review_pipeline, budget: "pipelines", dollars: 2000)
   }

   when user.id == "github-actions:example-org/release-notes" {
     limit(reason: release_notes_pipeline, budget: "pipelines", dollars: 100)
   }
   ```

2. Add a `limit` rule that names the budget and the amount, in whole US dollars.

When several rules apply to a person, the highest limit wins, and `unlimited` wins over every limit.
Without a rule the budget's `default` applies.

## Take a budget off some people

Use `unlimited` for the budget, as the example does for pipelines.
The pipelines show both directions: the budgets meant for people don't count for them, and the monthly budget `pipelines` counts only for the two a rule names.

## Set the limit of one person

A rule can name a person by their ID:

```sigil
when user.id == "entra:<object-id>" {
  limit(reason: research_project, budget: "weekly", dollars: 5000)
}
```

For limits of many single people, keep a CSV file under `userLimits`, which needs no change to a policy.
A row there wins over every rule for that person.
[Give groups models and budgets](../configure/groups-and-budgets.md#set-limits-for-single-users) shows the file.

## Test the rule

Add a case to `policies/budget/main_test.yaml`:

```yaml
roots: GatewayBudget
cases:
  - name: engineering gets a higher weekly limit
    input:
      user: { id: "entra:eva", groups: [engineering] }
    expect:
      outcome_in_order:
        - decision: limit
          reason: engineering_plan
          payload: { budget: weekly, dollars: 600 }
  - name: a person without a rule keeps the defaults of the configuration
    input:
      user: { id: "entra:eva", groups: [sales] }
    expect:
      outcome_in_order: []
```

## Check that it worked

1. Check and test the tree:

   ```bash
   aigw policy check policies
   aigw policy test policies
   ```

2. Validate the configuration against the rules:

   ```bash
   aigw config validate --config aigw.yaml
   ```

   A rule that names a budget the configuration lacks is an error.
   A budget without a default that no rule gives to anyone is a warning:

   ```text
   warning  Budget "pipelines" limits nobody who was asked for. Set its `default`, or give people a limit with a rule.
   ```

   The warning appears for the example configuration, because its rules for `pipelines` name single users and the validation asks for groups only.

3. Compare the limits with the ones before the change:

   ```console
   $ aigw config diff old.yaml --config aigw.yaml --old-policies old-policies
   budget     group engineering: session $25.00, weekly $400.00, fable-weekly $40.00 -> session $25.00, weekly $600.00, fable-weekly $40.00
   ```

The new limit applies within about a minute of the tree being published.
Money already spent in the window still counts.

## Related

- [How budgets are counted](../../understanding/budgets.md#whose-limit-applies) says whose limit applies.
- [GatewayBudget](../../reference/policies/gateway-budget.md) lists the inputs and the two decisions.
- [`budgets`](../../reference/configuration.md#budgets) lists the kinds of window.
