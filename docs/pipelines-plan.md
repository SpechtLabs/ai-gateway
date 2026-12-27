# Design of pipelines

This is a design that is not built yet.
It moves the decisions of the gateway, who may use what and where a request goes, out of the YAML configuration and into [Sigil](https://github.com/spechtlabs/sigil) policies.
It is part of release 0.1, so the first release has one form of configuration and nobody has to move from another.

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

## What moves and what stays

Today a rule about who or where is a key in the YAML file, and each key has its own matching rules.
The YAML keeps what exists, and Sigil gets what is decided.

| Today, in YAML | After |
|---|---|
| `upstreams`, `models`, `mcp.servers`, `auth`, `state`, `store` | Stay in YAML. They name things and say how to reach them |
| `modelGroups`, `mcp.groups` | Stay in YAML. A group is a name for several things, and rules use the name |
| `modelAccess`, `mcp.access` | Rules of the kind `GatewayAccess` |
| `aliases` | Arms of `GatewayModel` that answer with `serve`, and can depend on the person |
| `routes`, `dataPolicies` | Rules of the kind `GatewayModel` |
| The translation the gateway picks by itself | Rules of the kind `GatewayTranslation` |
| `budgets[].limits`, the lines for a group or a user | Rules of the kind `GatewayBudget`. The windows and defaults stay in YAML |
| `upstreams[].dropParams` with `clients` and `models` | The decision `drop` of `GatewayTranslation` |
| `policies/request`, `policies/tool`, `policies/secrets` | Unchanged |

What the gateway enforces by itself does not move, because a rule must not be able to switch it off:
the proof of zero data retention, the health of an upstream, its quota, the counting of budgets, and the conversion of encrypted reasoning.
A rule states a requirement, and the gateway decides whether an upstream meets it right now.

## Access

`GatewayAccess` is a collecting kind: every rule that matches adds what it grants, as `modelAccess.grants` do today.

```sigil
policy gateway.access: GatewayAccess@1

when true {
  models(reason: everyone, groups: ["general"])
  servers(reason: everyone, groups: ["common"])
}

when "engineering" in user.groups {
  models(reason: engineering_builds_with_it, groups: ["fable"])
}

when "sre" in user.groups {
  servers(reason: on_call, groups: ["production"])
}

when user.id == "github-actions:example-org/code-review" {
  models(reason: review_pipeline, groups: ["sonnet"])
}
```

Model access and MCP server access are the same decision with two names, in one file.
A group marked `restricted` in YAML is granted only by a rule that names it, as today.
The gateway evaluates the policy once per person and policy version and keeps the answer, so listing models costs what it costs today.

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
let zdr    = ["bedrock-zdr"]
let claude = ["bedrock", "foundry-claude"]
// Fill the Bedrock quota first, and let Azure take what is over.
let gpt    = [{upstream: "bedrock", until: 80}, {upstream: "foundry-gpt"}]

match model.name {
  like "claude-fable-*" => route(reason: must_not_be_stored, via: zdr, retention: none)
  like "claude-*"       => route(reason: bedrock_first, via: claude)
  like "gpt-*"          => route(reason: fill_bedrock_quota, via: gpt)
}

when "eu-only" in user.groups {
  require(reason: eu_contract, residency: eu)
}
```

A pipeline is a named list, because the mapping from a name to its upstreams is a table and not a decision.
`until` is the share of the upstream's quota, in percent, up to which new sessions start there.

`require` is collected from every rule that matches, and the strictest requirement wins.
It is what a line of `dataPolicies` does today.

### Which arm wins

A request for Fable fits two arms, and the first one that fits wins, as in a switch.
Order counts inside one `match` block, where a reader sees it, and nowhere else.
Two `when` rules, or two files, do not depend on their order, which is what lets two teams own two files.
Two blocks that both route the same model are a conflict that `sigil check` reports.

Two other ways were considered and dropped.
Ranking the reasons of rules, `protected` before `family`, decides the winner in another file by a word, and every new case needs a new word.
Rules that exclude each other, `like "claude-*" and not fable`, work in Sigil today, but every general rule lists its exceptions.

Every decision has a reason, as everywhere in Sigil.
With `match` deciding which arm wins, a reason no longer ranks anything and says why the rule exists.
The trace reads "went to `bedrock-zdr` because `must_not_be_stored`".

### A model can stand for another

An arm can answer a model name with another name, which is what `aliases` do today, with conditions.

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

- A chain is at most four names long, and `aigw policy check` refuses a chain that is longer or that comes back to a name.
- Access, price and budget are those of the model that answers. A name that stands for a model a person may not use is refused for that person.
- A session keeps the model it started with. A rule that changes mid-session applies to the next session, because a prompt cache and encrypted reasoning belong to one model.
- The answer carries the name the client asked for, and the trace and the usage record carry both.

### Translation is stated once

The gateway already translates between Messages, Responses and Chat Completions in Go.
This policy does not change how, it states which pairs a deployment allows:

```sigil
policy gateway.translate: GatewayTranslation@1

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
A pair without a rule is refused, and `aigw policy check` names every model that such a gap would break.
`pass` forwards the request byte for byte, as today.
`drop` replaces `upstreams[].dropParams`.

### What the gateway does with the list

The gateway walks the list in order and takes the first upstream that it may use.
It skips an upstream that is unhealthy, over its `until`, without the proof the route asks for, or outside the residency the request needs, and records the reason.
That record is the decision trace of today, with the rule's place in the policy added to it.
A running session stays where it started, as today, and moves along the same pipeline when its upstream fails.

Evaluating a policy is work in memory without I/O, so the separation of deciding and acting holds, and so does shadow mode.
Sigil's documentation gives about 2 µs for a realistic policy and about 25 µs for 64 matching rules.

## MCP

Who may use a server is part of `GatewayAccess` above.
What a server gets is a route with one step and no translation, of the kind `GatewayServerRoute`:

```sigil
policy gateway.mcp: GatewayServerRoute@1

when server.name == "github" {
  via(reason: own_sign_in, auth: user)
}

when server.name == "deploy" and "sre" in user.groups {
  via(reason: on_behalf, auth: exchange, audience: "api://deploy")
}
```

The address of a server and its credentials stay in YAML.
Rules for single tools stay in `policies/tool`.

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

The highest limit a person gets wins, as today.

## Changes to Sigil

These policies need a Sigil that is ahead of version 0.8.
All ten changes are agreed, and they ship in one minor version of Sigil before the gateway builds on them.
Order still never wins between rules or files.
A `match` is its own block next to `when`, and it states its order where a reader sees it.

| | Change | What it gives this design |
|---|---|---|
| 1 | The Go loader takes one bundle with policies of several kinds, as the command line tool does | One `policies` tree instead of a folder and a loader call per kind |
| 2 | A host can ask for every policy of a kind that no other policy invokes | No `main.sigil` that only lists other files. A new file takes part by being there |
| 3 | A module that holds constants only has no kind | Group names and model patterns are written once and used by every kind |
| 4 | Record and list literals in payloads | A step can carry `until` next to its upstream |
| 5 | A list built from a list, such as the names of all upstreams in a region | A pipeline can say "every upstream in the EU" |
| 6 | Tests can expect the results of a collecting kind in order | Tests of collected requirements |
| 7 | A broken document stops the kinds that reach it, not all of them | A typo in a pipeline does not take down secret detection |
| 8 | A `match` block with ordered arms. The first arm that fits wins, inside the block only | Specific before general without rules that list their exceptions |
| 9 | A policy declares the reasons it uses, where the kind allows it | Reasons that say why a rule exists, such as `must_not_be_stored`, without a list in the kind that grows with every deployment |
| 10 | A lint warns about a reason that every rule of a policy uses | No labels that exist to fill a slot |

## No migration

Release 0.1 is the first release, and nobody runs an earlier form of the configuration.
So the YAML keys for decisions are removed without a period in which both forms work, and without a command that converts one into the other.

`aigw policy check`, `aigw policy test` and `aigw usage explain` work for the new kinds as they do for the present ones.

## Steps

| | Delivers | Done when |
|---|---|---|
| P0 | The changes to Sigil, in a release of Sigil | The gateway's present policies load from one tree without a `main.sigil` |
| P1 | `GatewayAccess` for models and MCP servers. `modelAccess` and `mcp.access` are removed | Every access test of today passes against the policy |
| P2 | `GatewayModel` and `GatewayTranslation`, the check of format pairs, the trace with rule positions | Every routing, failover and retention test of today passes against the policies. `routes`, `dataPolicies`, `aliases` and `dropParams` are removed |
| P3 | `GatewayServerRoute` and `GatewayBudget` | The tests for MCP sign-in and for limits pass against the policies |
| P4 | The guides, the example configuration and the deployment files are written for policies | No guide mentions a removed key, and the end-to-end suite runs on the example policies |
