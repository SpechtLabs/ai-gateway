# Design of pipelines

This is a design that is not built yet.
It moves the decisions of the gateway, who may use what and where a request goes, out of the YAML configuration and into [Sigil](https://github.com/spechtlabs/sigil) policies.
The [roadmap](/roadmap.html) has it as the work after release 0.1.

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
| `aliases` | The decision `serve` of `GatewayModel`, which can depend on the person |
| `routes`, `dataPolicies` | Rules of the kinds `GatewayModel` and `GatewayPipeline` |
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
  models(reason: team, groups: ["general", "fable"])
}

when "sre" in user.groups {
  servers(reason: team, groups: ["common", "production"])
}

when user.id == "github-actions:example-org/code-review" {
  models(reason: pipeline, groups: ["sonnet"])
}
```

Model access and MCP server access are the same decision with two names, in one file.
A group marked `restricted` in YAML is granted only by a rule that names it, as today.
The gateway evaluates the policy once per person and policy version and keeps the answer, so listing models costs what it costs today.

## Routes

A route answers three questions, and each has its own policy and its own kind.
A rule that answers all three at once, "Claude from Codex goes to Bedrock, translated", is the form this design rejects: it is long, and it repeats the translation in every rule.

| Policy | Question | Reads | Returns |
|---|---|---|---|
| `GatewayModel` | Which pipeline does this model take, and what must be proven about data? | The person and the model | The name of a pipeline, retention, residency |
| `GatewayPipeline` | Which upstreams does a pipeline try, in order? | The pipeline and the person | A list of steps |
| `GatewayTranslation` | How does the client's format reach the format a step speaks? | Both formats and the client | A translation, and the parameters to drop |

### A model names its pipeline

```sigil
policy gateway.models: GatewayModel@1

// Fable must not be stored.
when model.name like "claude-fable-*" {
  route(reason: protected, pipeline: "zdr", retention: none)
}

when model.name like "claude-*" {
  route(reason: family, pipeline: "claude")
}

when model.name like "gpt-*" {
  route(reason: family, pipeline: "gpt")
}

when "eu-only" in user.groups {
  require(reason: residency, residency: eu)
}
```

A request gets one `route`.
The kind ranks its reasons, `protected` before `pinned` before `family`, so the rule for Fable beats the rule for all of Claude without either excluding the other.
That ranking replaces "first match wins", which Sigil does not have: its rules do not depend on their order in a file, and that is what lets two teams own two files.

`require` is collected from every rule that matches, and the strictest requirement wins.
It is what a line of `dataPolicies` does today.

### A model can stand for another

A rule can answer a model name with another name, which is what `aliases` do today, with conditions.

```sigil
// A name that moves with each release.
when model.name == "claude-opus-latest" {
  serve(reason: latest, as: "claude-opus-5-6")
}

// A retired model. Its requests go where the newest go.
when model.name == "claude-opus-4-5" {
  serve(reason: retired, as: "claude-opus-latest")
}

// One team tries the next version first.
when model.name == "claude-opus-latest" and "platform" in user.groups {
  serve(reason: preview, as: "claude-opus-5-7")
}
```

For someone on the platform team two rules match `claude-opus-latest`, and the ranking of reasons decides: `preview` is ranked before `latest`.
The gateway evaluates the policy again with the new name until a rule answers with `route`.
So `claude-opus-4-5` becomes `claude-opus-latest`, then `claude-opus-5-6`, then the pipeline `claude`.
Four rules bound this:

- A chain is at most four names long, and `aigw policy check` refuses a chain that is longer or that comes back to a name.
- Access, price and budget are those of the model that answers. A name that stands for a model a person may not use is refused for that person.
- A session keeps the model it started with. A rule that changes mid-session applies to the next session, because a prompt cache and encrypted reasoning belong to one model.
- The answer carries the name the client asked for, and the trace and the usage record carry both.

### A pipeline lists its upstreams

```sigil
policy gateway.pipelines: GatewayPipeline@1

when pipeline == "zdr" {
  steps(reason: defined, via: [{upstream: "bedrock-zdr"}])
}

when pipeline == "claude" {
  steps(reason: defined, via: [{upstream: "bedrock"}, {upstream: "foundry-claude"}])
}

// Fill the Bedrock quota first, and let Azure take what is over.
when pipeline == "gpt" {
  steps(reason: defined, via: [{upstream: "bedrock", until: 80}, {upstream: "foundry-gpt"}])
}
```

The order of the list is the order of the pipeline.
`until` is the share of the upstream's quota, in percent, up to which new sessions start at that step.
A pipeline that a model names and no rule defines is refused by `aigw policy check`.

### Translation is stated once

The gateway already translates between Messages, Responses and Chat Completions in Go.
This policy does not change how, it states which pairs a deployment allows:

```sigil
policy gateway.translate: GatewayTranslation@1

when from == to {
  pass(reason: same_format)
}

when from == responses and to == messages {
  translate(reason: supported, with: responses_to_messages)
}

when from == messages and to == responses {
  translate(reason: supported, with: messages_to_responses)
}

when to == messages and client.name == "codex" {
  drop(reason: unsupported, params: ["parallel_tool_calls"])
}
```

The gateway asks once per step, with the client's format and the format the step's upstream speaks for the model.
A pair without a rule is refused, and `aigw policy check` names every pipeline that such a gap would break.
`pass` forwards the request byte for byte, as today.
`drop` replaces `upstreams[].dropParams`.

### What the gateway does with a pipeline

The gateway walks the steps in order and takes the first one that it may use.
It skips a step whose upstream is unhealthy, over the step's `until`, without the proof the route asks for, or outside the residency the request needs, and records the reason.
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
  limit(reason: team, budget: "weekly", dollars: 600)
}

when "ci" in user.groups {
  unlimited(reason: pipeline, budget: "session")
}
```

The highest limit a person gets wins, as today.

## Changes to Sigil

These policies need a Sigil that is ahead of version 0.8.
Seven changes are agreed, and the gateway is built on them.
None adds "first match wins".

| | Change | What it gives this design |
|---|---|---|
| 1 | The Go loader takes one bundle with policies of several kinds, as the command line tool does | One `policies` tree instead of a folder and a loader call per kind |
| 2 | A host can ask for every policy of a kind that no other policy invokes | No `main.sigil` that only lists other files. A new file takes part by being there |
| 3 | A module that holds constants only has no kind | Group names and model patterns are written once and used by every kind |
| 4 | Record and list literals in payloads | A step can carry `until` next to its upstream |
| 5 | A list built from a list, such as the names of all upstreams in a region | A pipeline can say "every upstream in the EU" |
| 6 | Tests can expect the results of a collecting kind in order | Tests of collected requirements |
| 7 | A broken document stops the kinds that reach it, not all of them | A typo in a pipeline does not take down secret detection |

## Moving a configuration over

1. `aigw config migrate` writes the policies that decide what the YAML decides, with a test case for each line it replaced.
1. For one release the gateway takes either form and refuses a file that has both for the same decision.
1. `aigw shadow` compares the decisions of both forms on live traffic before anybody is moved.
1. The release after that removes the YAML keys.

`aigw policy check`, `aigw policy test` and `aigw usage explain` work for the new kinds as they do for the present ones.

## Steps

| | Delivers | Done when |
|---|---|---|
| P0 | The seven changes to Sigil, in a release of Sigil | The gateway's present policies load from one tree without a `main.sigil` |
| P1 | `GatewayAccess` for models and MCP servers, `aigw config migrate` for `modelAccess` and `mcp.access` | The example configuration and its migrated policies give the same answer for every person of a recorded day |
| P2 | `GatewayModel`, `GatewayPipeline` and `GatewayTranslation`, the check of pipelines and format pairs, the trace with rule positions | A shadow run of a day's traffic shows no request that would go elsewhere |
| P3 | `GatewayServerRoute` and `GatewayBudget` | The same comparison for MCP calls and for limits |
| P4 | The YAML keys are removed, and the guides are written for policies | No guide mentions a removed key |
