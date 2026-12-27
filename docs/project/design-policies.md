---
title: Design of policies and pipelines
icon: mdi:pipe
---

This page is a design record: it keeps the decisions behind the gateway's policies and their reasons as they were taken.
What was built is described in [Rules and inventory](../understanding/policies.md), and the kinds with their inputs and decisions are in [Policies](../reference/policies/index.md).
Where this record and those pages differ, those pages describe the gateway as it is.

This is the design behind the policies of the gateway.
The decisions, who may use what and where a request goes, are [Sigil](https://github.com/spechtlabs/sigil) policies, and the YAML configuration names what exists.
It is part of release 0.1, so the first release has one form of configuration.

The five kinds of this design, their example policies and the tests of those are in the repository's `policies` directory, and `aigw policy check`, `test` and `eval` know them.
The gateway takes every decision named here from them, and [the steps](#steps) list what that took.
[Lay out the policy tree](../guides/policies/layout.md) starts the guides, and [Policies](../reference/policies/index.md) is the reference.

## The model

The gateway connects three things.

```mermaid
flowchart LR
  C[Clients<br>Claude Code, Codex, scripts<br>each speaks one format] --> P[Pipeline<br>rules in Sigil]
  P --> U[Upstreams<br>Bedrock, Foundry, Anthropic<br>each speaks some formats]
  M[MCP clients] --> Q[Pipeline<br>rules in Sigil] --> S[MCP servers]
```

- A **client** sends a request in one format, as one person, for one model.
- An **upstream** is a provider account that speaks some formats and keeps data in some way.
- A **pipeline** is what connects them for one request: the upstreams to try in order, the translation each of them needs, and the data retention each must prove.

For MCP the pipeline is shorter: a person calls a tool of a server, and the rule says whether they may and which sign-in the server gets.
Nothing is translated.

## What is data and what is decided

A rule about who or where as a key in a YAML file needs its own matching rules for every key.
So the YAML keeps what exists, and Sigil gets what is decided.

| What | Where it lives |
|---|---|
| `upstreams`, `models`, `mcp.servers`, `auth`, `state`, `store` | YAML. They name things and say how to reach them |
| Who may use which models and MCP servers | Rules of the kind `GatewayAccess` |
| Short names, names that move, retired models | Arms of `GatewayModel` that answer with `serve`, and can depend on the person |
| The upstreams of a model, retention and residency | Rules of the kind `GatewayModel` |
| Which formats are translated into which | Rules of the kind `GatewayTranslation` |
| The limit of a group or a person in a budget | Rules of the kind `GatewayBudget`. The windows and defaults are in YAML |
| Parameters an upstream rejects | The decision `drop` of `GatewayTranslation` |
| Requests, tools of MCP servers, secrets | The kinds `GatewayRequest`, `GatewayTool` and `SecretFinding` |

What the gateway enforces by itself is no rule, because a rule must not be able to switch it off:
the proof of zero data retention, the health of an upstream, its quota, the counting of budgets, and the conversion of encrypted reasoning.
A rule states a requirement, and the gateway decides whether an upstream meets it right now.

## Access

`GatewayAccess` is a collecting kind: every rule that matches adds what it grants.

```sigil
policy gateway.access: GatewayAccess@1

when true {
  models(reason: everyone, names: ["*"], except: ["claude-fable-*"])
  servers(reason: everyone, names: ["docs", "github"])
}

when "engineering" in user.groups {
  models(reason: engineering_builds_with_it, names: ["claude-fable-*"])
}

when "sre" in user.groups {
  servers(reason: on_call, names: ["deploy"])
}

when user.id == "github-actions:example-org/code-review" {
  models(reason: review_pipeline, names: ["claude-sonnet-*"])
}
```

Model access and MCP server access are the same decision with two names, in one file.
A rule names models and MCP servers directly, or by a pattern, and `except` leaves names out of one grant.
Changed on 2026-12-27, before release 0.1: the first design had named groups in YAML (`modelGroups`, `mcp.groups`) and lists of restricted groups that only a rule by name could grant.
They were removed in favour of names in the rules, because a reader needed both files to see what a rule gave, and a `let` or a module already names a list.
A rule under `when true` gives everyone something, and nobody gets anything without a rule.
The gateway evaluates the policy once per request, in memory.

## Routes

A route answers two questions, and each has its own policy and its own kind.
A rule that answers both at once, "Claude from Codex goes to Bedrock, translated", is the form this design rejects: it is long, and it repeats the translation in every rule.

| Policy | Question | Reads | Returns |
|---|---|---|---|
| `GatewayModel` | Which upstreams does this model take, in order, and what must be proven about data? | The person and the model | A list of upstreams, retention, residency, or the name of the model that answers instead |
| `GatewayTranslation` | How does the client's format reach the format an upstream speaks? | Both formats and the client | A translation, and the parameters to drop |

### A model takes a list of upstreams

```sigil
policy gateway.models: GatewayModel@1

// Named lists. The order is the order of failover.
let zdr    = [Step(upstream: "bedrock-zdr")]
let claude = [Step(upstream: "bedrock"), Step(upstream: "foundry-claude")]
// Fill the Bedrock quota first, and let Azure take what is over.
let gpt    = [Step(upstream: "bedrock", until: 80), Step(upstream: "foundry-gpt")]

match model.name {
  like "claude-fable-*" => route(reason: must_not_be_stored, via: zdr, retention: none)
  like "claude-*"       => route(reason: bedrock_first, via: claude)
  like "gpt-*"          => route(reason: fill_bedrock_quota, via: gpt)
}

when "eu-only" in user.groups {
  require(reason: eu_contract, residency: "eu")
}
```

A pipeline is a named list, because the mapping from a name to its upstreams is a table and not a decision.
Each entry is a `Step`, a value with the upstream's name and what holds for it in this list.
`until` is the share of the upstream's quota, in percent, up to which new sessions start there.

`require` is collected from every rule that matches, and the strictest requirement wins.

### Which arm wins

A request for Fable fits two arms, and the first one that fits wins, as in a switch.
Order counts inside one `match` block, where a reader sees it, and nowhere else.
Two `when` rules, or two files, do not depend on their order, which is what lets two teams own two files.
Two blocks that both route the same model in different ways are a conflict, and the request is refused.

Two other ways were considered and dropped.
Ranking the reasons of rules, `protected` before `family`, decides the winner in another file by a word, and every new case needs a new word.
Rules that exclude each other, `like "claude-*" and not fable`, work without `match`, but every general rule lists its exceptions.

Every decision has a reason, as everywhere in Sigil.
With `match` deciding which arm wins, a reason no longer ranks anything and says why the rule exists.
The trace reads "went to `bedrock-zdr` because `must_not_be_stored`".

### A model can stand for another

An arm can answer a model name with another name, and can depend on the person.

```sigil
match model.name {
  // One team tries the next version first.
  "claude-opus-latest" if "platform" in user.groups => serve(reason: preview_for_platform, as: "claude-opus-5-7")
  // A name that moves with each release.
  "claude-opus-latest"                              => serve(reason: current_release, as: "claude-opus-5-6")
  // A retired model. Its requests go where the newest go.
  "claude-opus-4-5"                                 => serve(reason: retired, as: "claude-opus-latest")

  like "claude-*" => route(reason: bedrock_first, via: claude)
}
```

The gateway evaluates the policy again with the new name until an arm answers with `route`.
So `claude-opus-4-5` becomes `claude-opus-latest`, then `claude-opus-5-6`, then the list `claude`.
Four rules bound this:

- A chain is at most four names long. A request whose chain is longer or comes back to a name is refused with status 503 and the code `policy_unavailable`. `aigw policy check` looks at the rules alone and finds neither. `aigw config validate` reports both as errors when the chain starts at a name under `models` or at a name such a chain passes through, and it reports a `serve` that ends in a name `models` doesn't have. A loop among names that no `models` entry leads to is only found at request time.
- Access, price and budget are those of the model that answers. A name that stands for a model a person may not use is refused for that person.
- A session keeps the model it started with. A rule that changes mid-session applies to the next session, because a prompt cache and encrypted reasoning belong to one model.
- The answer carries the name the client asked for, and the trace and the usage record carry both.

### Translation is stated once

The gateway translates between Messages, Responses and Chat Completions in Go.
This policy says nothing about how. It states which pairs a deployment allows:

```sigil
policy gateway.translation: GatewayTranslation@1

when from == to {
  pass(reason: same_format)
}

when from == responses and to == messages {
  translate(reason: claude_speaks_messages, with: responses_to_messages)
}

when from == messages and to == responses {
  translate(reason: gpt_speaks_responses, with: messages_to_responses)
}

when to == messages and client.name == "codex" {
  drop(reason: bedrock_rejects_it, params: ["parallel_tool_calls"])
}
```

The gateway asks once per upstream of the request, with the client's format and the format the upstream speaks for the model.
A pair without a rule is refused, and `aigw config validate` warns about every model that such a gap would break.
`pass` forwards the request byte for byte.
`drop` removes parameters an upstream rejects, and can depend on the upstream, the model and the client.

### What the gateway does with the list

The gateway walks the list in order and takes the first upstream that it may use.
It skips an upstream that is unhealthy, over its `until`, without the proof the route asks for, or outside the residency the request needs, and records the reason.
That record is the decision trace, and it carries the rule's place in the policy.
A running session stays where it started, and moves along the same pipeline when its upstream fails.

Evaluating a policy is work in memory without I/O, so the separation of deciding and acting holds, and so does shadow mode.
Sigil's documentation gives about 2 µs for a realistic policy and about 25 µs for 64 matching rules.

## MCP

Who may use a server is part of `GatewayAccess` above.
What a server gets is a route with one step and no translation, of the kind `GatewayServerRoute`:

```sigil
policy gateway.server: GatewayServerRoute@1

when server.name == "deploy" and "sre" in user.groups {
  via(reason: on_behalf, auth: "exchange", audience: "api://deploy")
}
```

The address of a server and its credentials stay in YAML.
A rule can only name the sign-in the server is configured for, because the gateway has no other credentials for it, and can give the token of a server with `auth: exchange` another audience.
A rule that names another sign-in refuses the call, and `aigw config validate` reports it.
Rules for single tools are of the kind `GatewayTool`.
Without a rule, the server's configured `auth` applies.
Without a `servers` grant nobody may use a server, as for models.

## Budgets

The windows of a budget and its default stay in YAML.
A rule gives a person another limit:

```sigil
policy gateway.budget: GatewayBudget@1

when "engineering" in user.groups {
  limit(reason: engineering_plan, budget: "weekly", dollars: 600)
}

when "ci" in user.groups {
  unlimited(reason: pipelines_run_long, budget: "session")
}
```

A row of the limits file for a person wins, then the highest limit the rules give, where `unlimited` is above any number, then the `default`.
`dollars: 0` closes the models of the budget.

## Changes to Sigil

These policies need a Sigil that is ahead of version 0.8.
All ten changes are in Sigil 0.9.0.
Order still never wins between rules or files.
A `match` is its own block next to `when`, and it states its order where a reader sees it.

| | Change | What it gives this design |
|---|---|---|
| 1 | The Go loader takes one bundle with policies of several kinds, as the command line tool does | One `policies` tree instead of a folder and a loader call per kind |
| 2 | A host can ask for every policy of a kind that no other policy invokes | No `main.sigil` that only lists other files. A new file takes part by being there |
| 3 | A module that holds constants only has no kind | Group names and model patterns are written once and used by every kind |
| 4 | A policy builds a value of a struct type of the kind, `Step(upstream: "bedrock", until: 80)` | A step can carry `until` next to its upstream |
| 5 | A list built from a list, `collect u in upstreams: Step(upstream: u)` | A pipeline can say "every upstream in the EU" |
| 6 | Tests can expect the results of a collecting kind in order | Tests of collected requirements |
| 7 | A broken document stops the kinds that reach it, not all of them | The gateway can name the kind that is broken. It still publishes a tree only when every kind compiles, so every replica keeps the whole last version until then |
| 8 | A `match` block with ordered arms. The first arm that fits wins, inside the block only | Specific before general without rules that list their exceptions |
| 9 | A decision can take reasons that policies name, `reason: no_route \| any` in the kind | Reasons that say why a rule exists, such as `must_not_be_stored`, without a list in the kind that grows with every deployment |
| 10 | A lint warns about a reason that every rule of a policy uses | No labels that exist to fill a slot |

## No migration

Release 0.1 is the first release, and nobody runs an earlier form of the configuration.
So there are no YAML keys for decisions, no period in which two forms work, and no command that converts one into the other.

`aigw policy check`, `aigw policy test` and `aigw usage explain` work for every kind in the same way.

## Steps

All five steps are done.

| | Delivers | Done when |
|---|---|---|
| P0 | The changes to Sigil, in release 0.9.0 | The gateway's policies load from one tree without a `main.sigil` that lists other files |
| P1 | `GatewayAccess` for models and MCP servers | The access tests pass against the policy |
| P2 | `GatewayModel` and `GatewayTranslation`, the cross-checks of `aigw config validate`, the trace with rule positions | The routing, failover and retention tests pass against the policies |
| P3 | `GatewayServerRoute` and `GatewayBudget` | The tests for MCP sign-in and for limits pass against the policies |
| P4 | The guides, the example configuration and the deployment files are written for policies | Every guide describes policies, and the end-to-end suite runs on the example policies |
