---
title: Give groups models and budgets
icon: mdi:account-group
---

Use this guide when a group of people should get models the others don't, a budget of its own, or a higher limit.
The configuration names the budgets, and two policies say who gets which models and which limit.

## Before you start

- A configuration with at least one model and a policy tree, as in [Write your first configuration](../../getting-started/first-configuration.md).
- The names of the groups your identity provider sends. `aigw groups get` lists the ones a running gateway knows, and [Users and groups](../../understanding/users-and-groups.md) explains where they come from.

## Add a budget for some models

Add a budget that counts a few models only, next to the one that counts all of them:

```yaml
budgets:
  - name: weekly
    window: { type: fixed, every: week, start: monday, timezone: Europe/Berlin }
    default: 50
  - name: frontier-weekly
    models: ["claude-fable-*"]            # counts these models only
    window: { type: fixed, every: week, start: monday, timezone: Europe/Berlin }
    default: 40
```

`models` takes names of models and patterns, and a budget without it counts every model.
Limits are US dollars.
`default` is the limit of everyone without another one.
[`budgets`](../../reference/configuration.md#budgets) lists the kinds of window.

## Give a group models and a limit

1. Add a rule to the access policy that gives the group the models:

   ```sigil
   policy gateway.access: GatewayAccess@1

   let frontier = ["claude-fable-*"]

   when true {
     models(reason: everyone, names: ["*"], except: frontier)
   }

   when "engineering" in user.groups {
     models(reason: engineering_builds_with_it, names: frontier)
   }
   ```

   A rule names models, or patterns such as `claude-fable-*`.
   `except` keeps the broad `*` from handing out your most expensive model, and the second rule gives it to the one group.

2. Give the group a higher limit with a policy of the kind `GatewayBudget`:

   ```sigil
   policy gateway.budget: GatewayBudget@1

   when "engineering" in user.groups {
     limit(reason: engineering_plan, budget: "weekly", dollars: 600)
   }
   ```

Every rule about access that applies adds what it gives.
Among the limits a person gets for one budget the highest wins, and every budget that matches a request has to have room.
[How budgets are counted](../../understanding/budgets.md#whose-limit-applies) has the rules for whose limit applies.

A group that nobody has gives nothing, so a misspelled group name fails closed.

## Set limits for single users

For more than a few single users, keep their limits out of the policies.

1. Write a CSV file with the columns `user`, `budget` and `limit`:

   ```csv
   user,budget,limit
   user-a@example.com,weekly,5000
   user-b@example.com,weekly,20
   ```

2. Name it under `userLimits`, as a local path or as `gs://bucket/object`:

   ```yaml
   userLimits: ./limits.csv
   ```

The gateway reads the file again every minute, and a row there wins over every rule for that person.
A `user` in the file is an ID or a sign-in name.
With several issuers write the whole ID, such as `entra:<object ID>`, because anything else means the user of every issuer with this ID or name.

## Change the limit of a user

For a lasting change, edit the file with user limits and put it where the gateway reads it.
For a file in a bucket:

```bash
gcloud storage cp limits.csv gs://example-project-aigw-limits/limits.csv
```

It applies within a minute, and money already spent in the window still counts.

For a single exception, grant extra dollars on the admin page instead.
They end with the window.

## Check that it worked

1. Validate the configuration with its policies:

   ```bash
   aigw config validate --config aigw.yaml
   ```

   A rule that names a budget the configuration lacks is an error, and the command exits with 1.
   A name or pattern in a grant that fits no model of the configuration is a warning, because it is most often a typo.
   The line `Groups the rules were asked for:` lists every group it found in the file and in the rules.
   A group you expected and don't see there is misspelled somewhere.

2. Compare with the configuration from before the change:

   ```console
   $ aigw config diff old/aigw.yaml --config aigw.yaml
   budget     everyone else: weekly $50.00 -> weekly $50.00, frontier-weekly $40.00
   budget     group ai-admins: weekly $50.00 -> weekly $50.00, frontier-weekly $40.00
   budget     group engineering: weekly $50.00 -> weekly $600.00, frontier-weekly $40.00
   ```

   [See what a change does before it ships](preview-a-change.md) describes the command.

The budgets are configuration, so they take effect with a new revision of the gateway.
The policies and the user limits reload while the gateway runs, within about a minute.

## Related

- [Grant models and MCP servers](../policies/access.md) and [Give a group a higher budget](../policies/budgets.md) go through the two policies rule by rule.
- [GatewayAccess](../../reference/policies/gateway-access.md) and [GatewayBudget](../../reference/policies/gateway-budget.md) list the inputs and decisions.
