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
| `upstreams`, `models`, `aliases`, `mcp.servers`, `auth`, `state`, `store` | Stay in YAML. They name things and say how to reach them |
| `modelGroups`, `mcp.groups` | Stay in YAML. A group is a name for several things, and rules use the name |
| `modelAccess`, `mcp.access` | Rules of the kind `GatewayAccess` |
| `routes`, `dataPolicies`, the `formats` of a model at an upstream | Rules of the kind `GatewayRoute` |
| `budgets[].limits`, the lines for a group or a user | Rules of the kind `GatewayBudget`. The windows and defaults stay in YAML |
| `upstreams[].dropParams` with `clients` and `models` | A field of the route, `drop` |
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

`GatewayRoute` is a collecting kind too.
Each rule that matches adds one step, and the steps of a request, sorted by `order`, are its pipeline.

```sigil
policy gateway.route: GatewayRoute@1

let claude = model.name like "claude-*"

// Fable must not be stored: one account, and a proof before every call.
when model.name like "claude-fable-*" {
  via(reason: protected, order: 1, upstream: "bedrock-zdr", retention: none)
}

// Claude in its own format where the upstream speaks it.
when claude and not (model.name like "claude-fable-*") and request.format == messages {
  via(reason: native, order: 1, upstream: "bedrock")
  via(reason: failover, order: 2, upstream: "foundry-claude")
}

// Codex speaks Responses. Claude does not, so the route says how it gets there.
when claude and not (model.name like "claude-fable-*") and request.format == responses {
  via(reason: translated, order: 1, upstream: "bedrock", translate: responses_to_messages, drop: ["parallel_tool_calls"])
  via(reason: failover, order: 2, upstream: "foundry-claude", translate: responses_to_messages, drop: ["parallel_tool_calls"])
}

// Fill the Bedrock quota first, and let Azure take what is over.
when model.name == "gpt-6.1-sol" {
  via(reason: quota, order: 1, upstream: "bedrock", until: 80)
  via(reason: overflow, order: 2, upstream: "foundry-gpt")
}

when "eu-only" in user.groups {
  require(reason: residency, residency: eu)
}
```

A step has these fields.

| Field | Meaning | Default |
|---|---|---|
| `order` | The place of the step in the pipeline. Two steps with the same number are a mistake the check reports | required |
| `upstream` | A key of `upstreams` | required |
| `translate` | The translation the step needs, such as `responses_to_messages`. Without one the request is passed on byte for byte | `none` |
| `retention` | What the upstream must prove before the call: `any`, `efs` or `none` | `any` |
| `until` | The share of the upstream's quota, in percent, up to which new sessions start here | 100 |
| `drop` | Request parameters this upstream does not take | none |

`require` adds a requirement to every step of the request, which is what a line of `dataPolicies` does today.
The strictest requirement wins.

Translation is never implied.
A step whose upstream does not speak the client's format and that names no translation is refused by `aigw policy check`, with the formats the upstream speaks.
A step that names a translation the upstream does not need is refused the same way.

### Why steps carry a number

Sigil has no "first match wins".
Its rules do not depend on their order in the file, which is what makes a policy safe to split across files and teams.
A collecting kind returns its results in a defined order, but a policy test cannot assert that order.
So the order of a pipeline is data: a number in the step, which a test can read and a reviewer can see.

### What the gateway does with a pipeline

The gateway walks the steps in order and takes the first one that it may use.
It skips a step whose upstream is unhealthy, over the step's `until`, without the proof the step asks for, or outside the residency the request needs, and records the reason.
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

## What Sigil cannot express, and what follows

| Limit of Sigil 0.8 | Consequence for this design |
|---|---|
| A policy cannot build a struct or a list of structs | A step is one decision with flat fields, not a list in one decision |
| A decision cannot be made inside a loop | One rule names one upstream. A rule cannot say "every upstream in the EU" |
| No functions and no string concatenation in policies | Names of upstreams are written out |
| A policy and what it imports are of one kind | Constants shared by access and routes are parameters the gateway passes in, such as the names of groups |
| Tests compare the results of a collecting kind without their order | Steps carry `order` |

The second limit is the one that costs something.
A YAML line can say `upstreams: [bedrock, foundry-claude]`, and the policy needs two lines.
That is the verbosity this design accepts in return for one place that says what happens to a request.

## With a changed Sigil

Sigil is before its version 1.0, and seven changes to it would make these policies shorter.
None of them adds "first match wins": the order independence of rules is what lets two teams own two files.

| | Change | What it removes |
|---|---|---|
| 1 | The Go loader takes one bundle with policies of several kinds, as the command line tool does | A folder and a loader call per kind |
| 2 | A host can ask for every policy of a kind that no other policy invokes | The `main.sigil` that only lists other files |
| 3 | A module that holds constants only has no kind | Copies of group names per kind |
| 4 | Record and list literals in payloads | The `order` numbers |
| 5 | A list built from a list, such as the names of all upstreams in a region | One line per upstream |
| 6 | Tests can expect the results of a collecting kind in order | The reason order became data |
| 7 | A broken document stops the kinds that reach it, not all of them | A typo in a route that takes down secret detection |

With changes 1 to 4 a route is one decision that holds the whole pipeline, and `GatewayRoute` collects one result with ranked reasons.
A rule for a protected model then beats a rule for a family without either excluding the other:

```sigil
policy gateway.routes.claude: GatewayRoute@1

when model.name like "claude-fable-*" {
  route(reason: protected, steps: [
    {upstream: "bedrock-zdr", retention: none},
  ])
}

when model.name like "claude-*" and request.format == responses {
  route(reason: family, steps: [
    {upstream: "bedrock", translate: responses_to_messages},
    {upstream: "foundry-claude", translate: responses_to_messages},
  ])
}
```

This is the form to build if Sigil changes first, which is what this design recommends.

## Moving a configuration over

1. `aigw config migrate` writes the policies that decide what the YAML decides, with a test case for each line it replaced.
1. For one release the gateway takes either form and refuses a file that has both for the same decision.
1. `aigw shadow` compares the decisions of both forms on live traffic before anybody is moved.
1. The release after that removes the YAML keys.

`aigw policy check`, `aigw policy test` and `aigw usage explain` work for the new kinds as they do for the present ones.

## Steps

| | Delivers | Done when |
|---|---|---|
| P1 | `GatewayAccess` for models and MCP servers, `aigw config migrate` for `modelAccess` and `mcp.access` | The example configuration and its migrated policies give the same answer for every person of a recorded day |
| P2 | `GatewayRoute` with `via` and `require`, the check of translations, the trace with rule positions | A shadow run of a day's traffic shows no request that would go elsewhere |
| P3 | `GatewayServerRoute` and `GatewayBudget` | The same comparison for MCP calls and for limits |
| P4 | The YAML keys are removed, and the guides are written for policies | No guide mentions a removed key |
