---
title: Policies
icon: mdi:gavel
---

The gateway takes its decisions from [Sigil](https://github.com/spechtlabs/sigil) policies: who gets which models and MCP servers, where a model runs, which formats are translated, what a budget allows, and what happens to a request, a secret or a tool call.
The YAML configuration names what exists, and a policy decides about it.
This page describes the tree, the eight kinds and what the gateway does when a tree or a rule fails.
[Rules and inventory](../../understanding/policies.md) explains the split, and the guides from [Lay out the policy tree](../../guides/policies/layout.md) on show how to write each kind of rule.

## The tree

The setting [`policies`](../configuration.md#secrets-telemetry-and-policies) names a directory, a zip file, or `gs://bucket/object.zip`.
The gateway reads every file below it that ends in `.sigil`, in any layout, and skips files and directories whose names start with a dot.
All of them together may have 8 MB.

The header of a file names its policy and its kind:

```sigil
policy gateway.access: GatewayAccess@1
```

Every policy of a kind that no other policy invokes takes part, and their rules count together.
A new file therefore counts by being there, and two teams can each own a file of the same kind.
A header that names a kind the gateway doesn't have stops the whole tree from loading.

A module is a file without a kind.
It holds names marked `pub`, and a policy of any kind brings one in with `use`:

```sigil
module names

pub let pipelines = ["ci"]
```

```sigil
policy gateway.access: GatewayAccess@1

use names.{pipelines}
```

The repository's `policies` directory holds one example per kind, each with a `main_test.yaml` next to it.
`policies/kinds` holds every kind as a file, for your editor and for review.

## The kinds

| Kind | Decides | Collects | Without a rule |
|---|---|---|---|
| [`GatewayAccess`](gateway-access.md) | Which models and MCP servers a person gets | Every rule that applies | The person gets nothing |
| [`GatewayModel`](gateway-model.md) | Where a model runs, which model answers for a name, and what has to be proven about data | Every rule that applies | The model runs nowhere |
| [`GatewayTranslation`](gateway-translation.md) | Whether a client's format reaches an upstream's format, and which parameters are left out | Every rule that applies | The pair of formats is refused |
| [`GatewayServerRoute`](gateway-server-route.md) | Which audience the token for an MCP server has for a person | One decision | The server's configured `auth` and audience |
| [`GatewayBudget`](gateway-budget.md) | The limit of a person in a budget | Every rule that applies | The budget's `default` |
| [`GatewayRequest`](gateway-request.md) | Whether a request goes ahead | One decision | `allow` |
| [`SecretFinding`](secret-finding.md) | What happens to a secret in a prompt or in the arguments of a tool call | One decision | `flag` |
| [`GatewayTool`](gateway-tool.md) | Whether a person sees and calls a tool of an MCP server | One decision | `allow` |

A kind without any policy in the tree behaves like a kind whose rules never apply.
A tree that leaves out `GatewayAccess`, `GatewayModel` or `GatewayTranslation` therefore serves no model to anybody.

## Reasons

Every decision carries a reason.
The reasons of `GatewayRequest`, `SecretFinding` and `GatewayTool` are fixed lists, because their order settles which rule wins.
The decisions of the other five kinds take any name you write, such as `must_not_be_stored`, and the name says why the rule exists.
The reason and the file and line of the rule are what the gateway records with a decision.

## What a policy sees

A policy sees who is asking, with which program, for which model, server or tool.
It never sees a prompt, an answer or the value of a secret.
`GatewayTool` also sees the top-level arguments of a call, and the gateway writes those to no log.

Every kind that reads `user` gets the same four fields.

| Input | Type | Meaning |
|---|---|---|
| `user.id` | string | The person or machine as `issuer:claim`, such as `entra:<object ID>` or `github-actions:example-org/code-review`. It never changes |
| `user.name` | string | The sign-in name in lower case. Empty for a machine, and it can change |
| `user.issuer` | string | The `name` of the issuer in `auth.issuers` |
| `user.groups` | list of strings | The person's groups [from the token, the issuer and SCIM](../../understanding/users-and-groups.md#where-groups-come-from) |

## Loading

At its start `aigw all` compiles the whole tree, and a kind that doesn't compile stops the start.
It decides with the tree it read, from the first request on, and takes no other version from the shared state.
A `serve` replica has no files: it takes the version the workers published, and isn't ready without one.
A worker publishes the tree of its files once before it reports ready.

While it runs, a worker looks for a new version of the tree every minute and hands it to the replicas.
It publishes a tree only when every kind compiles.
With one broken kind every replica keeps the whole last version, the log of the worker names the file, the line and the problem, and the metric `aigw_document_invalid` is 1 with the label `document` for the policies until a tree compiles in full.

The setting `policies` can be left out.
The gateway then starts, nobody has access to a model, and every request for one is answered with status 403.

A tree without a single `.sigil` file is refused, since it is most likely the wrong directory.

For a bucket, `aigw policy pack <directory>` compiles the tree and writes it as one zip file.
The same policies always give the same file, test files stay out, and a tree in which a kind doesn't compile is not packed.

## When a rule can't be evaluated

A rule fails to evaluate when two rules of a kind with one decision disagree, or when a host function gets a value it can't read.
The gateway then takes the direction that opens nothing.
A request for a model that is refused for this reason gets status 503 with the code `policy_unavailable`, and the answer names no rule, file or upstream.

| Kind | The gateway |
|---|---|
| `GatewayAccess` | Gives the person nothing |
| `GatewayModel` | Refuses the request |
| `GatewayTranslation` | Treats the pair of formats as refused, so the upstream is left out |
| `GatewayServerRoute` | Refuses the call |
| `GatewayBudget` | Applies the defaults of the configuration, so no rule raises a limit |
| `GatewayRequest` | Refuses the request |
| `SecretFinding` | Blocks the request |
| `GatewayTool` | Hides the tool and refuses the call |

The metric `aigw_policy_errors_total` counts these.

## Commands

`aigw policy` is the Sigil command line with the gateway's kinds and functions built in, so a policy behaves there as it does in the server.

| Command | Does |
|---|---|
| `aigw policy check [path...]` | Parses and type-checks every policy and module, compiles them, and reports lints |
| `aigw policy test [path...]` | Runs the cases of the `*_test.yaml` files next to the policies |
| `aigw policy eval [path...]` | Evaluates one policy, or the roots of a kind, against an input and prints every decision with the conditions that held |
| `aigw policy explain [path...]` | Lists the decisions a policy can make, each with its conditions |
| `aigw policy pack <directory>` | Compiles the tree and writes it as a zip file |

[Commands](../commands.md#work-with-policies) lists the flags.

`aigw policy check` looks at the rules alone.
`aigw config validate` asks them about the models, MCP servers and budgets of a configuration.
It reports a rule that names an upstream or a budget the configuration doesn't have, a grant with a malformed pattern, and a `serve` that ends in a name `models` doesn't have, and exits with 1.
It warns about a model that no rule routes, about a pair of formats that no rule names, about a name in a grant that fits no model or MCP server, and about an MCP server that no rule grants.
