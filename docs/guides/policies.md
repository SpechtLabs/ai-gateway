---
title: Decide with policies
order: 6
icon: mdi:gavel
---

The YAML configuration lists what exists: upstreams, models, groups of models, MCP servers and budgets.
Who gets which of them, and where a request goes, is written as rules in [Sigil](https://github.com/spechtlabs/sigil).
This guide has one section for each thing you are likely to change, and every example is taken from the `policies` directory of the repository.
[The policy reference](../reference/policies.md) lists the inputs and decisions of every kind.

## Where the rules live

Copy the repository's `policies` directory next to your configuration and point the setting `policies` at it:

```yaml
policies: ./policies
```

```text
policies/
  access/main.sigil        who gets which model groups and MCP servers
  models/main.sigil        where a model runs
  translation/main.sigil   which formats reach an upstream
  budget/main.sigil        the limits of people
  server/main.sigil        which token audience an MCP server gets
  request/main.sigil       whether a request goes ahead
  secrets/main.sigil       what happens to a secret in a prompt
  tool/main.sigil          which tools of MCP servers people see and call
  kinds/                   the kinds as files, for your editor
```

The layout is yours to change.
The header of a file says which kind it is for, and every policy of a kind counts, so you can split `models/main.sigil` into a file per provider or let a team own a file of its own.
Each example has a `main_test.yaml` next to it, and the sections below add a case there for every rule.

A rule has a condition and one or more decisions, and every decision names a reason:

```sigil
when "engineering" in user.groups {
  models(reason: engineering_builds_with_it, groups: ["fable"])
}
```

For the five kinds about access, models, translation, MCP sign-in and budgets, the reason is a name you choose.
Pick one that says why the rule exists, because the trace of a request shows it next to the decision.

## Give a group access to models

Model groups are names for patterns, in the configuration:

```yaml
modelGroups:
  sonnet: ["claude-sonnet-*"]
  haiku: ["claude-haiku-*"]
  fable: ["claude-fable-*"]
  daybreak: ["gpt-daybreak-*"]
  general: ["*"]

restrictedModelGroups: [fable, daybreak]
```

A rule of the kind `GatewayAccess` hands a model group to people.
This is `policies/access/main.sigil` without its comments:

```sigil
policy gateway.access: GatewayAccess@1

when "ci" not in user.groups {
  models(reason: everyone, groups: ["general"])
  servers(reason: everyone, groups: ["common"])
}

when "engineering" in user.groups {
  models(reason: engineering_builds_with_it, groups: ["fable"])
}

when "security" in user.groups {
  models(reason: security_research, groups: ["daybreak"])
}

when user.id == "github-actions:example-org/code-review" {
  models(reason: review_pipeline, groups: ["sonnet"])
}

when user.id == "github-actions:example-org/release-notes" {
  models(reason: release_notes_pipeline, groups: ["haiku"])
}
```

Every rule that applies adds its groups, so somebody in `engineering` and `security` has `general`, `fable` and `daybreak`.
Nobody gets anything without a rule: a pipeline that signs in with the group `ci` matches none of the first three rules, and only the two pipelines named by their ID get a model.

To give another group a model group, add a rule:

```sigil
when "research" in user.groups {
  models(reason: research_evaluates_it, groups: ["fable"])
}
```

`restrictedModelGroups` keeps a broad pattern from handing out your most expensive model.
`general` matches every model by its pattern, and a model of a restricted group is left out of it all the same.
Only a rule that names `fable` gives Fable.

A group name in a rule is a role of the token or a SCIM group, by its display name or its object ID.
A group that nobody has gives nobody anything, so a misspelled name fails closed.
With several issuers, write a single user with the name of their issuer, as the two pipelines above are.

## Give a group MCP servers

Servers are grouped like models, under `mcp.groups`, and `mcp.restrictedGroups` works like `restrictedModelGroups`:

```yaml
mcp:
  groups:
    common: [docs, github]
    production: [deploy]
  restrictedGroups: [production]
```

The decision `servers` of the same policy hands a group out.
The example gives everyone but the pipelines the group `common`, and has this rule as a comment:

```sigil
when "sre" in user.groups {
  servers(reason: on_call, groups: ["production"])
}
```

A person who may not use a server gets the same answer as for a server that doesn't exist.
A deployment without `mcp.groups` needs no rule: everyone who can sign in may use every server.

## Route a model family with failover and a quota share

A policy of the kind `GatewayModel` says where a model runs.
`policies/models/main.sigil` holds one `match` block over the name of the model:

```sigil
policy gateway.models: GatewayModel@1

let bedrock = [Step(upstream: "bedrock")]

match model.name {
  "claude-opus-5" => serve(reason: short_name, as: "claude-opus-5-5")
  "deepseek-v4.1-flash" => serve(reason: short_name, as: "deepseek-v4.1-flash-1017")

  like "claude-fable-*" => route(reason: must_not_be_stored, via: [Step(upstream: "bedrock-zdr")], retention: none)
  like "claude-*" => route(reason: bedrock_first, via: [Step(upstream: "bedrock"), Step(upstream: "foundry-claude")])

  // Azure takes what Bedrock's quota can't: new sessions start on Bedrock
  // until 80 percent of its quota is used.
  "gpt-6.1-sol" => route(reason: fill_bedrock_quota, via: [Step(upstream: "bedrock", until: 80), Step(upstream: "foundry-gpt")])
  "gpt-5.6-luna" => route(reason: only_on_azure, via: [Step(upstream: "foundry-gpt")])
  like "gpt-*" => route(reason: only_on_bedrock, via: bedrock)

  in ["ergo-1.0", "kimi-k3", "glm-5.3", "minimax-m2.5"] => route(reason: only_on_bedrock, via: bedrock)
  like "grok-*" => route(reason: oracle_first, via: [Step(upstream: "oracle"), Step(upstream: "foundry-models")])
  like "deepseek-*" => route(reason: only_on_azure, via: [Step(upstream: "foundry-models")])
  "kimi-k3.1-pro" => route(reason: only_on_azure, via: [Step(upstream: "foundry-models")])
  "qwen3.8-27b" => route(reason: own_cluster, via: [Step(upstream: "oracle-dedicated")])
  "decision-1" => route(reason: own_deployment, via: [Step(upstream: "foundry-decision")])
}
```

The first arm that fits wins, as in a switch.
`claude-fable-5-2` fits `claude-fable-*` and `claude-*`, and takes the first, so the specific arm stands above the general one.
Order counts inside one `match` block and nowhere else: two `when` rules, or two files, never depend on their order.

`via` lists the upstreams in the order of failover.
For Claude that is Bedrock first and Azure second:

```sigil
like "claude-*" => route(reason: bedrock_first, via: [Step(upstream: "bedrock"), Step(upstream: "foundry-claude")])
```

A session stays on the upstream it started on while that one is healthy.
[How failover keeps a session alive](../understanding/failover.md) explains when it moves and what moving costs.

`until` on a step gives the upstream a share of its quota.
New sessions for `gpt-6.1-sol` start on Bedrock until 80 percent of its quota is used, and on Azure after that:

```sigil
"gpt-6.1-sol" => route(reason: fill_bedrock_quota, via: [Step(upstream: "bedrock", until: 80), Step(upstream: "foundry-gpt")])
```

The upstream needs `quota: { source: auto }` in the configuration for this, so that the gateway knows how full it is.
A step without `until` uses the upstream's own `newSessionsUntil`.

A list that several arms use gets a name with `let`, as `bedrock` does.
Every upstream a step names has to exist under `upstreams` and has to list the model, and a model that no arm fits runs nowhere.
`aigw config validate` warns about a model of the configuration that no rule routes.

Two blocks that route the same model in different ways are an error, and the request is refused with a message that names both rules.
To let two teams own two files, give each file models the other doesn't match.

## Publish a short name or retire a model

`serve` answers a name with another model.
The example publishes two short names:

```sigil
"claude-opus-5" => serve(reason: short_name, as: "claude-opus-5-5")
"deepseek-v4.1-flash" => serve(reason: short_name, as: "deepseek-v4.1-flash-1017")
```

A request for `claude-opus-5` is asked again as `claude-opus-5-5`, which fits `claude-*` and takes that route.
The answer carries the name the client sent, and the trace and the usage event carry both.

A retired model is the same statement with another reason.
An arm can also depend on the person, with `if` after the pattern, which lets one team try the next version under a name that moves:

```sigil
match model.name {
  "claude-opus-latest" if "platform" in user.groups => serve(reason: preview_for_platform, as: "claude-opus-5-7")
  "claude-opus-latest" => serve(reason: current_release, as: "claude-opus-5-5")
  "claude-opus-4-5" => serve(reason: retired, as: "claude-opus-latest")

  like "claude-*" => route(reason: bedrock_first, via: [Step(upstream: "bedrock"), Step(upstream: "foundry-claude")])
}
```

Here `claude-opus-4-5` becomes `claude-opus-latest`, then `claude-opus-5-5`, then the route.
Four rules bound what a name can do:

- A chain has at most four names, the one the client sent included. A request whose chain is longer, or comes back to a name, is refused. `aigw config validate` reports a loop and a chain of more than four names as errors, for every name it can start from: the names under `models` and the names their chains pass through. A loop among names that no `models` entry leads to is not found, and is refused at request time.
- Access, price and budget are those of the model that answers. A name that stands for a model a person may not use is refused for that person.
- A session keeps the model it started with. A changed rule applies to the next session, because a prompt cache and encrypted reasoning belong to one model.
- Put the `serve` arms above the `route` arms of the same block, since the first arm that fits wins.

## Require zero retention or residency

A route can ask for zero data retention itself, as the arm for Fable does:

```sigil
like "claude-fable-*" => route(reason: must_not_be_stored, via: [Step(upstream: "bedrock-zdr")], retention: none)
```

An upstream then qualifies only while the provider's own API confirms that it stores nothing.
[Zero data retention](../understanding/data.md#zero-data-retention) describes the proof.

`require` states a requirement apart from the route, for a group of people or for models that several arms route.
The example has two as comments:

```sigil
when "eu-only" in user.groups {
  require(reason: eu_contract, residency: "eu")
}

when model.name like "claude-fable-*" {
  require(reason: checked_with_the_provider, retention: none, allow: ["future_field", "new_tool_*"])
}
```

The first allows only upstreams marked `residency: eu` in the configuration, for every model the people of `eu-only` call.
The second names request fields and tool types under `allow`.
Under `retention: none` the gateway refuses a field or a tool type it doesn't know to work without storage, with a 400 that names it.
Once you have checked such a feature with the provider, allow it here, without waiting for a release.

Every `require` that applies counts, and the strictest wins.
A rule states a requirement and can't switch one off: whether an upstream meets it right now is for the gateway to find out.

## Allow a format pair and drop a parameter

A client speaks one format, and an upstream speaks some for a model.
A policy of the kind `GatewayTranslation` says which pairs your deployment allows.
`policies/translation/main.sigil` allows all of them:

```sigil
policy gateway.translation: GatewayTranslation@1

when from == to {
  pass(reason: same_format)
}

when from == messages and to == responses {
  translate(reason: claude_code_on_gpt, with: messages_to_responses)
}

when from == messages and to == chat {
  translate(reason: claude_code_on_open_models, with: messages_to_chat)
}

when from == responses and to == messages {
  translate(reason: codex_on_claude, with: responses_to_messages)
}

when from == responses and to == chat {
  translate(reason: codex_on_open_models, with: responses_to_chat)
}

when from == chat and to == messages {
  translate(reason: chat_clients_on_claude, with: chat_to_messages)
}

when from == chat and to == responses {
  translate(reason: chat_clients_on_gpt, with: chat_to_responses)
}
```

`pass` forwards a request that already has the upstream's format byte for byte.
`translate` names the translation, and `with` has to fit the two formats.
A pair without a rule is refused, so the gateway leaves that upstream out and asks the next one of the route.
`aigw config validate` warns about a model whose route no format of a client reaches.
To keep Codex away from Claude, for example, remove the rule with `responses_to_messages`.

`drop` removes parameters that an upstream rejects.
A rule can depend on the upstream, the model and the client:

```sigil
when upstream == "bedrock" and (model.name like "gpt-5*" or model.name like "gpt-6*") {
  drop(reason: bedrock_rejects_it, params: ["tool_choice"])
}

when client.name == "codex" and (model.name like "claude-*" or model.name in ["glm-5.3", "minimax-m2.5"]) {
  drop(reason: one_tool_call_at_a_time, params: ["parallel_tool_calls"])
}

when upstream in ["oracle", "oracle-dedicated"] {
  drop(reason: oracle_rejects_it, params: ["reasoning_effort", "reasoning.effort"])
}
```

A name with a dot is a path into the body, so `reasoning.effort` removes `effort` inside `reasoning`.
Every `drop` that applies counts, and each dropped parameter is named on the trace and in the usage event, without its value.

## Give a group another token audience at an MCP server

How the gateway signs in to a server is the server's `auth` setting in the configuration, and it applies to everyone.
A rule of the kind `GatewayServerRoute` states the sign-in for some people, and for a server with `auth: exchange` it can name another audience for their token.
`policies/server/main.sigil` has no rule and one example as a comment:

```sigil
policy gateway.server: GatewayServerRoute@1

when server.name == "deploy" and "sre" in user.groups {
  via(reason: act_as_the_person, auth: "exchange", audience: "api://deploy")
}
```

With it, a call of somebody in `sre` reaches the server `deploy` with a token made out for `api://deploy`, and everybody else gets the audience of the configuration.
The server needs `auth: exchange` and its `exchange` block, as [Tell a server who calls](mcp-servers.md#tell-a-server-who-calls) describes.

A rule can only name the way the server is configured for, because the gateway has no other credentials for it.
A rule that names another `auth`, or an audience for a server without `auth: exchange`, refuses the call for the people it applies to, and `aigw config validate` reports it.
Two rules that apply to the same server and person have to agree, and if they disagree the call is refused too.

## Give a group a higher budget

A budget has a name, a window, the models it counts and a default, in the configuration:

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

A rule of the kind `GatewayBudget` gives a person another limit, in whole US dollars.
This is `policies/budget/main.sigil` without its comments:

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

When several rules apply to a person, the highest limit wins, and `unlimited` wins over every limit.
Without a rule the budget's `default` applies.
The pipelines show both directions: the budgets meant for people don't count for them, and the monthly budget `pipelines` counts only for the two a rule names.

For limits of many single people, keep a CSV file under `userLimits`, which needs no change to a policy.
A row there wins over every rule for that person.
[How budgets are counted](../understanding/budgets.md#whose-limit-applies) says whose limit applies.

## Share names between files

A list that several policies need goes into a module, a file without a kind:

```sigil
module names

pub let eu = ["bedrock-eu", "foundry-eu"]
```

A policy of any kind brings the name in with `use`.
`collect` builds a list from a list, here a step for every upstream of the module:

```sigil
policy gateway.models: GatewayModel@1

use names.{eu}

match model.name {
  like "claude-*" if "eu-only" in user.groups => route(reason: eu_contract, via: collect u in eu: Step(upstream: u))
  like "claude-*" => route(reason: bedrock_first, via: [Step(upstream: "bedrock"), Step(upstream: "foundry-claude")])
}
```

## Check a change

`aigw policy check` parses and type-checks the whole tree and compiles it as the gateway does.
It names the file, the line and the fix:

```console
$ aigw policy check policies
policies/access/main.sigil:21:46 (gateway.access): error: decision models has no payload field "group"
   |
21 |   models(reason: engineering_builds_with_it, group: ["fable"])
   |                                              ^^^^^
   = help: did you mean "groups"? models takes reason: any, and groups: list<string>
```

A tree without problems ends with one line:

```console
$ aigw policy check policies
✓ checked 16 files, no problems found
```

## Test a rule

A file named `*_test.yaml` next to a policy holds cases: an input, and what the policy has to return for it.
For a kind that collects, a case lists the whole outcome under `outcome_in_order`.
These two are from `policies/access/main_test.yaml`:

```yaml
roots: GatewayAccess
cases:
  - name: engineering also gets Fable
    input:
      user: { id: "entra:eva", groups: [engineering] }
    expect:
      outcome_in_order:
        - decision: models
          reason: everyone
          payload: { groups: [general] }
        - decision: models
          reason: engineering_builds_with_it
          payload: { groups: [fable] }
        - decision: servers
          reason: everyone
          payload: { groups: [common] }
  - name: a pipeline without a rule of its own gets nothing
    input:
      user: { id: "github-actions:example-org/other", groups: [ci] }
    expect:
      outcome_in_order: []
```

`roots` names the kind, so the cases run against every policy of that kind together, as the gateway loads them, and still hold after you split a policy into several files.
The entries come in the order the evaluation returns them: by decision, in the order the kind declares them, and then by the place of the rule in the file.
`payload` compares the fields it lists.
A kind with one decision, such as `GatewayServerRoute` or `GatewayRequest`, expects `decision` and `reason` directly:

```yaml
roots: GatewayServerRoute
cases:
  - name: without a rule the configured sign-in of the server applies
    input:
      user: { id: "entra:eva", groups: [sre] }
      server: { name: deploy, groups: [production], auth: user }
    expect: { decision: configured, reason: no_rule_matched }
```

Write a case for every rule, and one for somebody no rule applies to.

```console
$ aigw policy test policies
ok    policies/access/main_test.yaml  7 cases
ok    policies/budget/main_test.yaml  5 cases
ok    policies/models/main_test.yaml  14 cases
ok    policies/request/main_test.yaml  2 cases
ok    policies/secrets/main_test.yaml  1 case
ok    policies/server/main_test.yaml  1 case
ok    policies/tool/main_test.yaml  3 cases
ok    policies/translation/main_test.yaml  13 cases
✓ 46 cases passed in 8 files
```

A failing case prints what it wanted and what it got, and the command exits with 1, so a pipeline stops on it.
`--run <expression>` picks cases by name, and `-v` lists the passing ones too.
Run `check` and `test` in the pull request that changes a policy, before the tree reaches a gateway.

## Explain a decision

`aigw policy eval` evaluates one policy against an input and prints every decision with the rule and the condition that led to it.
The input is a JSON or YAML object with the inputs of the kind.

```console
$ echo '{"user": {"id": "entra:eva", "groups": ["engineering"]}}' | aigw policy eval --policy gateway.access policies
gateway.access: 3 decisions
  models(reason: everyone)                    policies/access/main.sigil:16:3 (gateway.access)
    groups = ["general"]
  models(reason: engineering_builds_with_it)  policies/access/main.sigil:21:3 (gateway.access)
    groups = ["fable"]
  servers(reason: everyone)                   policies/access/main.sigil:17:3 (gateway.access)
    groups = ["common"]

trace: 3 candidates
  * models(reason: everyone)                    policies/access/main.sigil:16:3 (gateway.access)
      when "ci" not in user.groups
      groups = ["general"]
  * models(reason: engineering_builds_with_it)  policies/access/main.sigil:21:3 (gateway.access)
      when "engineering" in user.groups
      groups = ["fable"]
  * servers(reason: everyone)                   policies/access/main.sigil:17:3 (gateway.access)
      when "ci" not in user.groups
      groups = ["common"]
```

For a model, the trace names the arm of the `match` block that won:

```console
$ echo '{"user": {"id": "entra:eva"}, "model": {"name": "claude-fable-5-2"}}' | aigw policy eval --policy gateway.models policies
gateway.models: 1 decision
  route(reason: must_not_be_stored)  policies/models/main.sigil:21:28 (gateway.models)
    via = [{"until": none, "upstream": "bedrock-zdr"}]
    retention = none

trace: 1 candidate
  * route(reason: must_not_be_stored)  policies/models/main.sigil:21:28 (gateway.models)
      when match model.name { like "claude-fable-*" }
      via = [{"until": none, "upstream": "bedrock-zdr"}]
      retention = none
```

`eval` asks the policy once, so for a name that a `serve` answers it prints the `serve`, and you ask again with the new name.
Once you have split a kind over several files, `--roots GatewayModel` in place of `--policy` evaluates all of them together, as the gateway does.

For a request that already ran, `aigw usage explain <request ID>` shows what the gateway decided: how the name became a model, what let the person use it, which rule routed it, and every upstream of the route with the reason it was called or left out.
The lines about the name and about access name the rule that decided, with its file, its line and its reason.

## What happens when the tree changes

The policies reload while the gateway runs.
A worker looks for a new version every minute, checks that it compiles, and hands it to the replicas, without a new revision.

The worker publishes a tree only when every kind compiles.
If your change breaks one policy, every replica keeps the whole last version, so a mistake in a route can't switch off the rules about access or secrets.
The log of the worker names the file and the line, and `aigw_document_invalid` stays at 1 until a tree compiles in full.
A gateway doesn't start with a tree that doesn't compile either.

For a bucket, `aigw policy pack policies --out policies.zip` compiles the tree and writes the file to upload, and refuses a tree that doesn't compile.

A changed rule applies to the next request, with two exceptions that protect running work.
A session keeps the model a `serve` gave it, and it stays on the upstream it started on while that one is healthy.
