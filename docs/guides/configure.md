---
title: Write the configuration
order: 5
icon: mdi:file-cog
---

This guide builds the smallest configuration that serves one model to people who sign in with your identity provider, and then shows where the usual additions go.
[The configuration reference](../reference/configuration.md) lists every key, and [`config.example.yaml`](../config.example.yaml) is a full file with 32 models at five kinds of provider.

The gateway reads one YAML file.
A key it doesn't know stops it from starting, so a typo can't switch a rule off without anyone noticing.

## Start with one model

Save this as `aigw.yaml`.
It validates as it is; the placeholders in angle brackets and the host names are yours to replace.

```yaml
server:
  publicURL: "https://ai.example.com"

state:
  redis: { address: "valkey.internal:6379", password: "env://AIGW_REDIS_PASSWORD", tls: true }

store:
  postgres:
    address: "postgres.internal:5432"
    username: aigw
    password: "env://AIGW_POSTGRES_PASSWORD"

sealing:
  active: "2026-12"
  keys:
    - { id: "2026-12", secret: "env://AIGW_SEALING_KEY" }   # openssl rand -base64 32

auth:
  issuers:
    - name: company
      issuer: "https://login.example.com"
      audiences: ["<client-id>"]
      userClaim: sub
      nameClaim: email
      groupsClaim: groups
      maxTokenAge: 2h
  adminGroups: [ai-admins]

upstreams:
  anthropic:
    type: anthropic
    apiKey: "env://ANTHROPIC_API_KEY"
    residency: global
    models:
      - model: claude-sonnet-5-5
        price: { input: 2, output: 10, cacheRead: 0.1, cacheWrite: 2.5, cacheWrite1h: 4 }

routes:
  - { models: ["claude-*"], upstreams: [anthropic] }

modelGroups:
  general: ["*"]

modelAccess:
  default: [general]

budgets:
  - name: weekly
    window: { type: fixed, every: week, start: monday, timezone: Europe/Berlin }
    default: 50

models:
  - name: claude-sonnet-5-5
    displayName: Claude Sonnet 5.5
```

What each part decides:

- `auth.issuers` says whose tokens count. `userClaim` has to be a value that never changes for a person, because spend is stored under it; `groupsClaim` names the claim whose values the rest of the file calls a group.
- `upstreams` are the places a model runs, and `routes` put them in order for a model. The first route that matches a model wins.
- `models` is the list of what exists. A model that a provider has but this list lacks can't be called, so a provider's new release never appears by itself.
- `modelAccess` and `budgets` say who may call what and how much it may cost. Prices are US dollars per million tokens, limits are US dollars.
- `sealing` protects encrypted reasoning on its way through the clients; [failover](../understanding/failover.md#sealing) depends on it.

Secrets are never values in this file.
A field that holds one takes a reference: `env://NAME` for an environment variable, `file:///path` for a file, or `gcp-sm://project/name` for Google Secret Manager.

## Check it

```console
$ aigw config validate --config aigw.yaml
Groups the rules use: ai-admins. Compare them with the app roles of your identity provider.
aigw.yaml is valid: 1 models at 1 upstreams.
```

The first line matters more than it looks.
A group that nobody has grants nothing, so a misspelled group name fails closed, and this list is where you catch it.

Validation reports every problem in one run, in words that name the place:

```console
$ aigw config validate --config aigw.yaml
Error: The configuration has 3 problem(s).
  - Route 1 names the unknown upstream "anthropc".
  - No route leads "claude-sonnet-5-5" to an upstream that lists it.
  - Budget "weekly" counts the model group "frontier", which is not in `modelGroups`.
```

It also prints warnings, for what is allowed and probably not meant.
With several issuers in `auth.issuers`, a rule such as `{ user: ada@example.com }` is for whoever has this name at any of them, so write the whole ID with the issuer: `{ user: "entra:<object ID>" }`.

`aigw config schema > aigw.schema.json` writes a JSON Schema, which gives an editor completion and marks unknown keys while you type.

## Look up prices and names

Typing prices by hand works for one model and not for thirty.
`aigw config resolve` asks the providers for the exact model string, the price and the context window of every model, and writes them to `aigw.lock.yaml` next to the configuration.
Review that file and deploy it with the configuration: the running gateway reads nothing else, so a new deployment at a provider can't change your traffic.
On a disk the gateway finds it next to the configuration.
For a bucket, `aigw config bundle` joins the two into one file, because the generation you deploy names one object.

```bash
aigw config resolve --config aigw.yaml            # signs in to the providers
aigw config resolve --config aigw.yaml --public   # public price lists only
```

A `price` in the configuration still wins over the lock file, which is how a negotiated rate goes in.
For a rate that covers every model of an upstream, set `discount: 10%` on the upstream instead, which lowers the looked-up rates and leaves the ones you typed alone.
A model without any price is refused, because it would pass every budget; `price: free` is the one way to say that a model costs nothing per token.

`aigw models explain <model>` shows where each value of a model came from:

```console
$ aigw models explain claude-sonnet-5-5 --config aigw.yaml
claude-sonnet-5-5 at anthropic
  price.input         2                         config
  price.output        10                        config
  price.cacheRead     0.1                       config
  price.cacheWrite    2.5                       config
  price.cacheWrite1h  4                         config
  residency           global                    config
  retention           no rule                   default
  access              everyone without a grant  config (modelAccess)
```

## Add a second provider

Failover needs nothing more than a second upstream in the route.
List the model there too, and put the upstreams in the order you prefer:

```yaml
upstreams:
  bedrock:
    type: bedrock
    region: us-east-1
    role: "arn:aws:iam::<account>:role/aigw"
    profileScope: global
    residency: global
    models:
      - model: claude-sonnet-5-5   # `aigw config resolve` finds the profile and the price

routes:
  - { models: ["claude-*"], upstreams: [bedrock, anthropic] }
```

A session stays on the upstream it started on while that one is healthy.
[How failover keeps a session alive](../understanding/failover.md) explains when it moves and what moving costs.

## Give groups different models and budgets

Model groups are patterns, grants hand them to groups of people, and grants add up.
`restricted` marks model groups that only a grant by name opens, so that a broad pattern such as `*` doesn't hand out your most expensive model:

```yaml
modelGroups:
  general: ["*"]
  frontier: ["claude-fable-*"]

modelAccess:
  restricted: [frontier]
  default: [general]                      # people that no grant matches
  grants:
    - { group: engineering, models: [general, frontier] }
    - { group: sales, models: [general] }

budgets:
  - name: weekly
    window: { type: fixed, every: week, start: monday, timezone: Europe/Berlin }
    default: 50
    limits:
      - { group: engineering, limit: 600 }
      - { user: user-a@example.com, limit: unlimited }
  - name: frontier-weekly
    models: frontier                      # counts these models only
    window: { type: fixed, every: week, start: monday, timezone: Europe/Berlin }
    default: 40
```

Every budget that matches a request has to have room.
[How budgets are counted](../understanding/budgets.md) has the rules for whose limit applies.

For more than a few single users, keep their limits out of this file.
`userLimits` names a CSV file, local or `gs://bucket/object`, that the gateway reads again every minute:

```csv
user,budget,limit
user-a@example.com,weekly,5000
user-b@example.com,weekly,20
```

## Keep data where it has to stay

`dataPolicies` are rules about providers, checked before a prompt leaves the gateway.
Every rule that matches applies, and the strictest one wins.

```yaml
dataPolicies:
  - { models: ["claude-fable-*"], retention: none }   # only where nobody stores prompts
  - { groups: [eu-only], residency: eu }              # only upstreams marked `residency: eu`
```

`retention: none` is strict in two ways.
An upstream qualifies only while the provider's own API confirms that it stores nothing, and a request that uses a field or tool type the gateway doesn't know to be free of storage is refused with a 400 that names it.
Once you have checked such a feature with the provider, allow it in the rule, without waiting for a release:

```yaml
dataPolicies:
  - { models: ["claude-fable-*"], retention: none, allow: [future_field, "new_tool_*"] }
```

## See what a change does before it ships

```console
$ git show main:aigw.yaml > old.yaml
$ git show main:aigw.lock.yaml > old.lock.yaml
$ aigw config diff old.yaml --config aigw.yaml
budget     group engineering: weekly $50.00 -> weekly $600.00, frontier-weekly $40.00
budget     user user-a@example.com: weekly $50.00 -> weekly unlimited, frontier-weekly $40.00
route      claude-sonnet-5-5: anthropic (claude-sonnet-5-5) -> bedrock (claude-sonnet-5-5), then anthropic (claude-sonnet-5-5)
```

Each line is one consequence: who gains or loses a model, whose budget changes, and which model runs somewhere else.
Run it in the pull request that changes the file; `Nothing changes for anybody.` is the answer for a change without effect.

A changed configuration takes effect with a new revision of the gateway, never while it runs.
[Roll out a new version](rollout.md) describes how to try it on copies of real requests first.
Two files do reload while the gateway runs, within a minute: the user limits and the policies.
