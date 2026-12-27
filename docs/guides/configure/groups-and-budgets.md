---
title: Give groups models and budgets
icon: mdi:account-group
---

Use this guide when a group of people should get models the others don't, a budget of its own, or a higher limit.
The configuration names the model groups and the budgets, and two policies hand them to people.

## Before you start

- A configuration with at least one model and a policy tree, as in [Write your first configuration](../../getting-started/first-configuration.md).
- The names of the groups your identity provider sends. `aigw groups get` lists the ones a running gateway knows, and [Users and groups](../../understanding/users-and-groups.md) explains where they come from.

## Name the model groups and the budgets

1. Give a name to the models that belong together, and mark the groups that only a rule by name may give:

   ```yaml
   modelGroups:
     general: ["*"]
     frontier: ["claude-fable-*"]

   restrictedModelGroups: [frontier]
   ```

   A model group is a list of patterns.
   `restrictedModelGroups` keeps a broad pattern such as `*` from handing out your most expensive model: `general` matches every model, and a model of `frontier` is left out of it all the same.

2. Add a budget that counts these models only:

   ```yaml
   budgets:
     - name: weekly
       window: { type: fixed, every: week, start: monday, timezone: Europe/Berlin }
       default: 50
     - name: frontier-weekly
       models: frontier                      # counts these models only
       window: { type: fixed, every: week, start: monday, timezone: Europe/Berlin }
       default: 40
   ```

   Limits are US dollars.
   `default` is the limit of everyone without another one.
   [`budgets`](../../reference/configuration.md#budgets) lists the kinds of window.

## Hand them to a group

1. Add a rule to the access policy that gives the group the model group:

   ```sigil
   policy gateway.access: GatewayAccess@1

   when true {
     models(reason: everyone, groups: ["general"])
   }

   when "engineering" in user.groups {
     models(reason: engineering_builds_with_it, groups: ["frontier"])
   }
   ```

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

   A rule that names a model group or a budget the configuration lacks is an error, and the command exits with 1.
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

The model groups and the budgets are configuration, so they take effect with a new revision of the gateway.
The policies and the user limits reload while the gateway runs, within about a minute.

## Related

- [Grant models and MCP servers](../policies/access.md) and [Give a group a higher budget](../policies/budgets.md) go through the two policies rule by rule.
- [GatewayAccess](../../reference/policies/gateway-access.md) and [GatewayBudget](../../reference/policies/gateway-budget.md) list the inputs and decisions.
