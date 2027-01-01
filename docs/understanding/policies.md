---
title: Rules and inventory
icon: mdi:gavel
---

A gateway configuration answers two different sorts of question.
The first sort is about what exists: which provider accounts there are, how to reach them, which models they serve, which budgets have which window.
The second is about what is decided: who may use a model, where a model runs, whether a request goes ahead.

Most gateways put both into one YAML file, and the second sort doesn't fit there.
A rule about who or where, written as a key in YAML, needs its own way of matching for every key: one syntax for groups, another for model patterns, a third for clients.
The LiteLLM configuration this gateway replaces shows where that leads: thousands of generated lines, with a deployment per model, provider and client quirk, and a second deployment only to drop one parameter for one client.

In ai-gateway the YAML file keeps the inventory, and [Sigil](https://github.com/spechtlabs/sigil) policies hold the rules.
This page explains where the line runs, why each question has a kind of policy of its own, and what the gateway does when a rule is missing or broken.

## What is data and what is decided

| What | Where it lives |
|---|---|
| Upstreams, models, MCP servers, sign-in, the stores | YAML. They name things and say how to reach them |
| The windows of a budget and its default | YAML |
| Who may use which models and MCP servers | Rules |
| Short names, names that move, retired models | Rules |
| The upstreams of a model, and what must be proven about data | Rules |
| Which formats are translated into which, and which parameters an upstream rejects | Rules |
| The limit of a group or a person in a budget | Rules |
| What happens to a request, a secret or a tool call | Rules |

A mapping from a name to a thing is a table, and a table reads well in YAML.
A decision has a condition, and a condition reads well in a language that was made for it:

```sigil
policy gateway.access: GatewayAccess@1

when "ci" not in user.groups {
  models(reason: everyone, names: ["*"], except: ["claude-fable-*"])
}

when "engineering" in user.groups {
  models(reason: engineering_builds_with_it, names: ["claude-fable-*"])
}
```

The rules name the models themselves, or a pattern over their names.
An earlier design kept named groups of models and of MCP servers in the YAML file, and a second list of the groups that a broad pattern must not hand out.
A reader then needed both files to see what a rule gave, and the second list changed what a group in the first one meant.
A group is only a name for a list, and the policy language has names for lists: a `let` in a file, or a module that several files share.
So the YAML file lists what exists, one model and one server at a time, and everything about who gets which of them is in the rules.

A rule says who gets what and why, and it is typed: a field that doesn't exist or a decision the kind doesn't have fails when the policy loads, with the file and the line.

A third category is neither.
What the gateway enforces by itself is no rule, because a rule must not be able to switch it off: the proof of zero data retention, the health of an upstream, its quota, the counting of budgets, and the conversion of encrypted reasoning.
A rule states a requirement, such as `retention: none`, and the gateway decides whether an upstream meets it right now.

## One kind per question

A request passes several questions on its way, and each one is a kind: a contract that names the inputs a rule can read and the decisions it can make.

```mermaid
flowchart LR
  Q[Request] --> R[GatewayRequest<br/>may it go ahead?]
  R --> A[GatewayAccess<br/>which models?]
  A --> M[GatewayModel<br/>which model answers,<br/>which upstreams, what proof?]
  M --> T[GatewayTranslation<br/>may this format<br/>reach that upstream?]
  T --> B[GatewayBudget<br/>which limit?]
  B --> S[SecretFinding<br/>what happens<br/>to a secret?]
  S --> P[Provider]
```

The picture leaves out detail that [How a request travels](request-path.md#the-steps) has, such as the models policy being asked first for the model a name stands for.
MCP has two more: `GatewayTool` decides whether a person sees and calls a tool, and `GatewayServerRoute` which audience a token for a server has.
A call to an MCP server also asks `GatewayAccess`, for the servers a person may use, and `SecretFinding`, for its arguments.

The kinds are separate because the questions are.
The design record gives the example that settled it: a single rule that says "Claude from Codex goes to Bedrock, translated" answers the routing and the translation at once.
It is long, and it repeats the translation in every rule.
With two kinds, the models policy says once where Claude runs, and the translation policy says once that Responses may reach Messages.

Separate kinds also give each question its own way of combining rules.
Access adds up: every rule that applies gives what it grants, so two teams can each own a file and neither can take away what the other gave.
A request has one outcome: the strongest decision wins, `deny` before `flag` before `allow`.
One contract could not hold both.

A kind also bounds what a rule can see.
No kind has the prompt, an answer or the value of a secret among its inputs, so a rule can't read them even by mistake.
[Policies](../reference/policies/index.md#the-kinds) has the table of all eight with their inputs and decisions.

## Order, and the one place it counts

Two `when` rules, or two files, never depend on their order.
That is what lets two teams own two files of the same kind.

Routing needs specific before general, though: Fable fits `claude-fable-*` and `claude-*`, and only one of them may route it.
The models policy does this with a `match` block, in which the first arm that fits wins:

```sigil
match model.name {
  like "claude-fable-*" => route(reason: must_not_be_stored, via: zdr, retention: none)
  like "claude-*"       => route(reason: bedrock_first, via: claude)
}
```

Order counts inside one `match` block, where a reader sees it, and nowhere else.
Two blocks that both route the same model in different ways are a conflict, and the request is refused.

Two other ways were considered and dropped.
Ranking the reasons of rules, `protected` before `family`, decides the winner in another file by a word, and every new case needs a new word.
Rules that exclude each other, `like "claude-*" and not fable`, work without `match`, but every general rule then lists its exceptions.

## A reason on every decision

Every decision carries a reason, and the gateway records it with the file and line of the rule.
A trace then reads "went to `bedrock-zdr` because `must_not_be_stored`", and a refusal can say which rule refused.
[How a request travels](request-path.md#why-a-request-went-where-it-went) shows where the reasons end up.

The reasons come in two sorts, and the difference follows from how a kind combines its rules.
In the kinds with one outcome, `GatewayRequest`, `SecretFinding` and `GatewayTool`, the reasons are a fixed list, because their order settles which rule wins when two give the same decision.
In the other five, a reason is any name the author writes.
Nothing ranks by it there, so it is free to say why the rule exists, and the kind doesn't need a list that grows with every deployment.

## What holds without a rule

A deployment starts with no rules, and people forget cases.
So each kind has an answer for the case nobody wrote down, chosen so that a missing rule about access opens nothing and a missing rule about screening blocks nothing.

| Question | Without a rule |
|---|---|
| Which models and MCP servers a person gets | Nothing |
| Where a model runs | Nowhere |
| Whether a format may reach an upstream | It may not |
| The limit in a budget | The budget's `default` |
| Whether a request goes ahead | It does |
| What happens to a secret | It is flagged |
| Whether a person sees and calls a tool | They do |
| The sign-in and audience at an MCP server | What the configuration says |

A tree that leaves out the access, models or translation policy therefore serves no model to anybody.
The three kinds that default to letting things through are the ones that only ever take away: a request rule can always deny more, and the limits below it still hold.

A role nobody has gives nothing, so a typo in a group name can't open a model.
A broad pattern is the one thing that can: `gpt-6*` in a rule for everyone also fits a model that only some people should get.
The rule itself has to leave that model out with `except`, and the grant for the few is a rule of its own, so both halves can be read in one file.

## When a rule cannot be evaluated

A rule can fail while it runs: two rules of a kind with one outcome disagree in a way the kind can't settle, or a function gets a value it can't read.
The policy engine then returns the kind's default, and for a request that default is `allow`.
A broken rule must not open the gateway, so the gateway looks at the error first and takes the direction that opens nothing: access gives nothing, a route or a request is refused, a pair of formats counts as not allowed, a secret blocks, a tool is hidden.
Only the budget policy falls back to the defaults of the configuration, which means that no rule raises a limit.

A request refused for this reason gets status 503 and the code `policy_unavailable`, and the answer names no rule, file or upstream.
[Policies](../reference/policies/index.md#when-a-rule-cant-be-evaluated) lists the behaviour for each kind.

## When a published tree is broken

The policies are one tree, and a replica always has a whole version of it.
A worker looks for a new version every minute and publishes it only when every kind compiles.
With one broken kind, every replica keeps the whole last version, the worker's log names the file, the line and the problem, and a metric stays raised until a tree compiles in full.

The tree also travels as one file, so an update is never half read.

A gateway that starts is stricter than one that runs: `aigw all` stops at its start when a kind doesn't compile or the tree can't be read.
It would otherwise decide with whatever the deployment before it published, under a configuration that is already the new one.
A `serve` replica reads no files, and the last valid tree is also kept in Postgres, so a new replica can start while the bucket holds a broken one.

A process that can read the tree decides with the version it read and with no other.
`aigw all` reads it before it answers anything and publishes it before it reports ready, and it leaves alone what a process with other files publishes.
That matters during a rollout, when the process before still runs and publishes its own tree every minute: without this, the new process would decide with the older rules until its own next turn.

Rules that change mid-session have one more limit.
A session keeps the model its name stood for when it started, because a prompt cache and encrypted reasoning belong to one model.

## Where the cross-checks run

A policy names things from the inventory, and the two can drift apart.
Three checks look at different halves.

`aigw policy check` looks at the rules alone: it parses, type-checks and compiles them, and knows nothing of a configuration.
`aigw policy test` runs the cases next to the policies.
`aigw config validate` asks the rules about the models, MCP servers and budgets of one configuration.
It reports a rule that names an upstream or a budget the configuration doesn't have, a grant with a malformed pattern, a chain of names that is too long or comes back to itself, and a `serve` that ends in a name `models` doesn't have.
It warns about a model that no rule routes, about a pair of formats that no rule names, about a name in a grant that fits nothing in the configuration, and about an MCP server that no rule grants.

One thing none of them can know is which groups people really have.
The file doesn't say, so the running gateway does: the web UI lists rules whose group is neither a SCIM group nor a role anyone signed in with.

`aigw policy` is the Sigil command line with the gateway's kinds and functions built in, so a rule behaves in a test as it does in the server.
[Check, test and explain rules](../guides/policies/test.md) is the guide, and [Publish a change to the rules](../guides/policies/publish.md) covers the way from a merge to the replicas.

## What this costs

There are two forms to learn and two places to look.
A question such as "why can't this person use this model" may end in the YAML file, where the model is listed, or in a rule, where it is granted or left out.
The trace of a request names the rule, which is the answer the design gives to that.

A rule sees facts and never text.
It can refuse a client that is too old and can't refuse a prompt about a topic.
And the facts about a client come from headers that anyone can set, so a rule about a client's name or version steers honest users and is no security boundary; access, budgets and the requirements about data depend on the signed token alone.

The design record of this split, with the changes it needed in Sigil, is [Design of policies and pipelines](../project/design-policies.md).
