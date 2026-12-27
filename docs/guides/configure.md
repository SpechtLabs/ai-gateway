---
title: Write the configuration
order: 5
icon: mdi:file-cog
---

This guide builds the smallest configuration that serves one model to people who sign in with your identity provider, and then shows where the usual additions go.
[The configuration reference](../reference/configuration.md) lists every key, and [`config.example.yaml`](../config.example.yaml) is a full file with 32 models at five kinds of provider.

The gateway reads two things.
One YAML file names what exists: the issuers, the upstreams, the models, groups of models and the budgets.
A directory of [Sigil](https://github.com/spechtlabs/sigil) policies decides about them: who gets which model, where it runs, and what a person may spend.
A key the YAML file doesn't know stops the gateway from starting, and so does a policy that doesn't compile, so a typo can't switch a rule off without anyone noticing.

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

modelGroups:
  general: ["*"]

budgets:
  - name: weekly
    window: { type: fixed, every: week, start: monday, timezone: Europe/Berlin }
    default: 50

policies: ./policies

models:
  - name: claude-sonnet-5-5
    displayName: Claude Sonnet 5.5
```

What each part says:

- `auth.issuers` says whose tokens count. `userClaim` has to be a value that never changes for a person, because spend is stored under it; `groupsClaim` names the claim whose values the rules call a group.
- `upstreams` are the places a model can run.
- `models` is the list of what exists. A model that a provider has but this list lacks can't be called, so a provider's new release never appears by itself.
- `modelGroups` gives a name to several models, for the rules about access and for budgets.
- `budgets` sets a window and the limit of everyone without another one. Prices are US dollars per million tokens, limits are US dollars.
- `sealing` protects encrypted reasoning on its way through the clients; [failover](../understanding/failover.md#sealing) depends on it.
- `policies` names the directory with the rules.

Secrets are never values in this file.
A field that holds one takes a reference: `env://NAME` for an environment variable, `file:///path` for a file, or `gcp-sm://project/name` for Google Secret Manager.

## Add the three policies a model needs

Nobody gets a model without a rule, no model runs without a route, and no format reaches an upstream without a rule that names it.
So the smallest gateway has three policies.
A gateway without the key `policies` starts, and answers every request for a model with a 403.
Save each in the directory `policies` next to `aigw.yaml`; the file names are yours to choose, because the header says what a file is.

`policies/access.sigil` gives everyone who can sign in the model group `general`:

```sigil
policy gateway.access: GatewayAccess@1

when true {
  models(reason: everyone, groups: ["general"])
}
```

`policies/models.sigil` sends every Claude model to the one upstream:

```sigil
policy gateway.models: GatewayModel@1

match model.name {
  like "claude-*" => route(reason: only_provider, via: [Step(upstream: "anthropic")])
}
```

`policies/translation.sigil` lets a request through that already has the upstream's format, which is all that Claude Code at Anthropic's own API needs:

```sigil
policy gateway.translation: GatewayTranslation@1

when from == to {
  pass(reason: same_format)
}
```

The repository's `policies` directory is the larger starting point: one example per kind, with every translation allowed and a test file next to each.
[Decide with policies](policies.md) goes through them rule by rule.

## Check it

Check the policies first:

```console
$ aigw policy check policies
✓ checked 3 files, no problems found
```

Then the configuration:

```console
$ aigw config validate --config aigw.yaml
warning  A request for "claude-sonnet-5-5" in the format responses or chat reaches no upstream of the rule at models.sigil:4: no rule of the policy about translation names the pair.
The rules were asked for every model, MCP server and budget of the configuration, for a person without groups and for each known group alone. Rules that depend on anything else, such as a single user, several groups together or the client, are not covered.
Groups the rules were asked for: ai-admins. Name the others with `--group`.
aigw.yaml is valid: 1 model at 1 upstream.
```

`validate` reads the policies the configuration names and asks them about every model, MCP server and budget.
The warning here is meant: this gateway takes Messages requests only, because the translation policy has one rule.
A model that no rule routes and a format that reaches no upstream are warnings, and a `serve` that ends in a name `models` doesn't have is an error.
The second line says what the check can't see, and `--group` names a group to ask for that the rules compare but the configuration doesn't list.

A group that nobody has gives nothing, so a misspelled group name fails closed, and the list of groups is where you catch it.

Validation reports every problem in one run, in words that name the place, and exits with 1.
A rule that names something the configuration doesn't have is such a problem, here an upstream with a typing mistake:

```console
$ aigw config validate --config aigw.yaml
error    The rule at models.sigil:4 routes "claude-sonnet-5-5" to the upstream "anthropc", which is not in `upstreams`.
warning  The rule at models.sigil:4 routes "claude-sonnet-5-5" to upstreams that don't list it. Run `aigw config resolve`, or list the model under `upstreams`.
The rules were asked for every model, MCP server and budget of the configuration, for a person without groups and for each known group alone. Rules that depend on anything else, such as a single user, several groups together or the client, are not covered.
Groups the rules were asked for: ai-admins. Name the others with `--group`.
Error: The policies and aigw.yaml disagree in 1 place.
  - Correct the rules or the configuration named above.
  - Run `aigw policy check` on the policies for mistakes in a rule itself.
```

The same holds for a model group, a group of MCP servers and a budget that a rule names and the configuration lacks.

With several issuers in `auth.issuers`, a rule that compares `user.name` is for whoever has this name at any of them.
Compare `user.id` with the whole ID in rules that matter, such as `user.id == "entra:<object ID>"`.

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
  price.input         2          config
  price.output        10         config
  price.cacheRead     0.1        config
  price.cacheWrite    2.5        config
  price.cacheWrite1h  4          config
  residency           global     config
  route               anthropic  policies (models.sigil:4, only_provider)
  retention           no rule    default
  access              everyone   policies
```

## Add a second provider

Failover needs a second upstream that lists the model, and a route that names both in the order you prefer:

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
```

```sigil
match model.name {
  like "claude-*" => route(reason: bedrock_first, via: [Step(upstream: "bedrock"), Step(upstream: "anthropic")])
}
```

A session stays on the upstream it started on while that one is healthy.
[How failover keeps a session alive](../understanding/failover.md) explains when it moves and what moving costs.

## Give groups different models and budgets

Model groups are patterns in the configuration, and a rule hands them to groups of people.
`restrictedModelGroups` names the model groups that only a rule by name gives, so that a broad pattern such as `*` doesn't hand out your most expensive model:

```yaml
modelGroups:
  general: ["*"]
  frontier: ["claude-fable-*"]

restrictedModelGroups: [frontier]

budgets:
  - name: weekly
    window: { type: fixed, every: week, start: monday, timezone: Europe/Berlin }
    default: 50
  - name: frontier-weekly
    models: frontier                      # counts these models only
    window: { type: fixed, every: week, start: monday, timezone: Europe/Berlin }
    default: 40
```

The access policy gets a rule for the group, and a policy of the kind `GatewayBudget` gives it a higher limit:

```sigil
when "engineering" in user.groups {
  models(reason: engineering_builds_with_it, groups: ["frontier"])
}
```

```sigil
policy gateway.budget: GatewayBudget@1

when "engineering" in user.groups {
  limit(reason: engineering_plan, budget: "weekly", dollars: 600)
}
```

Every rule about access that applies adds what it gives, and among the limits a person gets for one budget the highest wins.
Every budget that matches a request has to have room.
[How budgets are counted](../understanding/budgets.md) has the rules for whose limit applies.

For more than a few single users, keep their limits out of the policies.
`userLimits` names a CSV file, local or `gs://bucket/object`, that the gateway reads again every minute:

```csv
user,budget,limit
user-a@example.com,weekly,5000
user-b@example.com,weekly,20
```

## Keep data where it has to stay

Requirements about data are rules of the kind `GatewayModel`, checked before a prompt leaves the gateway.
A route can ask for zero data retention, and a `require` rule adds a requirement for some people or models:

```sigil
match model.name {
  like "claude-fable-*" => route(reason: must_not_be_stored, via: [Step(upstream: "bedrock-zdr")], retention: none)
}

when "eu-only" in user.groups {
  require(reason: eu_contract, residency: "eu")
}
```

Every requirement that applies counts, and the strictest wins.

`retention: none` is strict in two ways.
An upstream qualifies only while the provider's own API confirms that it stores nothing, and a request that uses a field or tool type the gateway doesn't know to be free of storage is refused with a 400 that names it.
Once you have checked such a feature with the provider, allow it in a rule, without waiting for a release:

```sigil
when model.name like "claude-fable-*" {
  require(reason: checked_with_the_provider, retention: none, allow: ["future_field", "new_tool_*"])
}
```

`residency: "eu"` allows only upstreams marked `residency: eu` in the configuration.

## See what a change does before it ships

```bash
git show main:aigw.yaml > old.yaml
git show main:aigw.lock.yaml > old.lock.yaml
aigw config diff old.yaml --config aigw.yaml
```

`aigw config diff` prints one line for each consequence: who gains or loses a model, which model runs somewhere else or under another retention, whose budget changes, and what costs something else.
It compares the policies too.
This is the example configuration against policies in which engineering had $400 a week, security had no rule for Daybreak, and `gpt-6.1-sol` ran on Bedrock alone:

```console
$ aigw config diff docs/config.example.yaml --config docs/config.example.yaml --old-policies old-policies
budget     group engineering: session $25.00, weekly $400.00, fable-weekly $40.00 -> session $25.00, weekly $600.00, fable-weekly $40.00
access     group security gains gpt-daybreak-blue-6-luna, gpt-daybreak-blue-6-sol
route      gpt-6.1-sol: bedrock (global.openai.gpt-6.1-sol) -> bedrock (global.openai.gpt-6.1-sol), then foundry-gpt (gpt-6.1-sol)
price      gpt-6.1-sol: bedrock $2 in / $10 out -> bedrock $2 in / $10 out, foundry-gpt $2 in / $10 out
```

The older ones are those the older configuration names, or the directory or zip file you give with `--old-policies`, and `--group` adds a group of people to compare for.
Run it in the pull request that changes the file or a policy; `Nothing changes for anybody.` is the answer for a change without effect.
It asks the rules for a person without groups and for each group alone, so a rule about a single user or about two groups together needs a case in `aigw policy test`, as [Decide with policies](policies.md#test-a-rule) shows.

A changed configuration takes effect with a new revision of the gateway, never while it runs.
[Roll out a new version](rollout.md) describes how to try it on copies of real requests first.
The policies and the user limits do reload while the gateway runs, within about a minute, so a new rule about access, a route or a limit needs no revision.
