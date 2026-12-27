---
title: Design goals
icon: mdi:compass-rose
---

A company that gives coding agents to a few thousand people ends up with a proxy between those agents and the model providers.
The proxy starts as a place for API keys and a price list, and then it has to answer harder questions: who may use the expensive model, which provider may see a prompt, why a session died when a provider had a bad hour, and what a request cost.
ai-gateway was written for those questions, as a replacement for a LiteLLM proxy of that size.

This page lists what the gateway holds to, and what each of those choices costs.
The other pages of this section explain one part each, and the long record with every numbered decision is [Design decisions](../project/design.md).

```mermaid
flowchart LR
  C[Coding agent] -- "a token of the<br/>identity provider" --> G[Gateway]
  G -- "rules decide, with a reason" --> G
  G -- "only with proof of<br/>what is stored" --> P1[Provider A]
  G -. "the session moves,<br/>converted" .-> P2[Provider B]
  G -- "names, numbers and codes,<br/>no prompt" --> L[Logs, usage, traces]
```

## Sign-in instead of API keys

A gateway with virtual keys has a second identity system.
Somebody creates a key for every person and every pipeline, hands it out and rotates it, and the key says nothing about the groups its owner is in today.
When a person changes teams or leaves, the key has to be found and changed by hand.

The gateway has no keys of its own.
Every request carries a token of the company's identity provider, checked in memory, and the groups of that person decide about models and budgets.
A pipeline signs in with the token its platform gives it, and a person the identity provider reports as disabled is out within seconds of that report.
[Sign-in without API keys](sign-in.md) explains how a coding agent gets such a token without anyone pasting one.

The cost is on the side of the clients.
A program that only takes a static key and can't run a command for it is not supported.
A program that reads its key once at start, as Kilo Code and Zed do, has to be started again when the token ends, often after an hour.
And a role that comes from the token changes only with the next token, which [Users and groups](users-and-groups.md#how-a-change-arrives) describes together with the ways around it.

## Translate instead of strip

Providers that serve the same model differ in what they accept.
Bedrock has no web search for Claude, refuses fields that Anthropic's own API takes, and reads beta names from another place.
A gateway can paper over that by removing what a provider rejects, and then a feature works at one provider and silently does nothing at the next.

The gateway's rule is to do the work instead.
Where the other side has an equivalent, it translates: a cache instruction becomes the cache markers themselves, a newer tool version becomes the older one if nothing is lost.
Where the provider lacks a feature the gateway can supply, the gateway supplies it, which is how [web search works at every provider](web-search.md) and how a list of fallback models is honoured on Bedrock.
What remains follows one rule, stated in [Translating between API formats](translation.md): a lost optimisation, such as a cache hint, is dropped and recorded, and a lost meaning, such as a server tool the other side doesn't have, is a 400 that names the feature.
Nothing is dropped silently.

This is the expensive goal.
Every difference between two providers is code in the gateway and a test, and the list grows with every provider and every release of a coding agent.
Some reproductions are not exact, such as the citation format of a search the gateway ran itself.
And the one deliberate exception stays visible: a [`drop` rule](../reference/policies/gateway-translation.md) removes a parameter an upstream rejects, by name, and the trace of the request says so.

## Proof before prompts

Some models are served under terms that let the provider keep prompts for 30 days unless the account has an exception.
Whether the exception applies can't be seen in an answer.
A provider whose approval lapsed, or an account in the wrong mode, answers normally and stores the data, and nobody learns of it.

So a model that a rule puts under `retention: none` is called only at an upstream whose own API confirms, right now, that nothing is stored.
A worker asks each provider once a minute, and no proof means no: the request is refused with a message that says the prompt was not sent, and the gateway never picks another model or an unproven provider instead.
[What is logged and what never is](data.md#zero-data-retention) has what counts as proof at each provider.

The price is availability.
A provider that offers zero retention by contract alone, with no API to check it, doesn't qualify, which rules out Claude on Foundry for such a model.
In the example configuration that leaves one upstream for Fable, so Fable has no failover.
A long outage of the workers stops these models after ten minutes, because the last proof expires.
One gap remains, and the same page names it: between two checks, somebody with admin rights at a provider could switch storage on.

## Rules as typed policies, with a reason on every decision

In a YAML rule engine, every question about who or where becomes a key, and every key needs its own way of matching people, models and clients.
The LiteLLM configuration this gateway replaces had thousands of generated lines, with a deployment per model, provider and client quirk.
When a request then goes somewhere unexpected, the answer is in the logs, if it is anywhere.

Here the YAML file names what exists: upstreams, models, MCP servers, the windows of budgets.
What is decided about them is a [Sigil](https://github.com/spechtlabs/sigil) policy, typed against a contract, so a typo in a field or a decision fails when the policy loads.
Every decision carries a reason, and the gateway records the reason with the file and line of the rule, which is what the [trace of a request](request-path.md#why-a-request-went-where-it-went) and every refusal are built from.
[Rules and inventory](policies.md) explains the split and why each question has a kind of its own.

Two things are given up.
An operator learns two forms, a configuration file and a policy language, where a single file would have looked simpler on the first day.
And a rule sees facts about a request and never its text, so a rule can't decide by what a prompt says.

## Nothing of a prompt in logs unless switched on

A gateway sees every prompt of an organization.
If it writes them down, it becomes a second copy of everything people showed a model, in a place with its own backups and its own readers.

By default the gateway records who asked which model for how many tokens at what cost, and nothing of what was said.
With `telemetry.content: none` the code that could read content for a trace is never asked for it, which is a stronger position than filtering afterwards.
Stored content and content in traces are two settings somebody has to turn on, each with limits of its own, and a request under `retention: none` is never recorded whatever they say.
[What is logged and what never is](data.md) goes through every store.

What this costs shows during an incident.
The trace of a request holds codes, names and numbers, and it doesn't repeat a provider's error message, since that can contain parts of the prompt.
To see what a request really sent, somebody has to turn `store.content` on first, and tell people that they did.

## No database on the request path

In a proxy that looks up a key in a database for every request, inference depends on that database.
A slow usage query slows a prompt, and an outage of the database is an outage of every coding agent.

The role that serves requests, `serve`, has no login for Postgres at all.
Between the arrival of a request and the call to the provider it makes one round trip to Redis and does everything else in memory, the evaluation of the policies included.
Prices, proofs, limits, the directory of users and the policies reach each replica as documents that the other roles publish.
[The parts and what each one does](architecture.md) explains the split, and [How a request travels](request-path.md) follows one request through it.

The trade is freshness for independence.
A change to the rules arrives within about a minute and a change in the directory within a few seconds, not at once.
Cost is added after a request ends, so a person can overspend by what they have in flight.
And Redis takes the place of the database as the thing inference needs: a replica goes on for five minutes without it and then refuses, because unlimited spending is worse than an outage.

## A session survives a provider

Sending one request to a second provider is easy.
The tenth turn of a coding session carries encrypted reasoning and compacted history that only the first provider can read, and the second answers it with a 400.
With the LiteLLM proxy this gateway replaces, each sub-agent of a GPT session failed on its first request after a move, and the parent chat failed for good once it received a sub-agent message.

The gateway seals what a provider encrypted in an envelope of its own, so that it knows the origin of every item, keeps a session at its provider while that one is healthy, and converts what the next provider can't read when a session has to move.
[How failover keeps a session alive](failover.md) explains each step.

No gateway can make this lossless.
A model reasons again for the turn that moved, a compaction is replaced by a summary with less detail, and that summary costs one extra model call at every compaction, charged to the person.
The sealing key becomes something to look after: a lost key loses compacted conversations.

## When in doubt, refuse

The goals pull in one direction when something is uncertain.
A rule that fails to evaluate refuses the request, a model without a price is blocked because it would pass every budget for free, a missing proof stops a protected model, and a Redis that comes back empty hands nobody a fresh budget.

The exceptions are few and each has its reason written next to it.
An upstream that is out after errors is still tried as the last resort, since trying a doubtful upstream beats refusing.
The limit on calls to an MCP server is not counted while Redis is away, because that limit protects a server from too many calls and losing it for a while is better than losing every tool.

## How this differs from a LiteLLM proxy

The gateway is a drop-in for a LiteLLM deployment on the client side: the same model names, paths and model lists.
What changes is behind them.

| | A LiteLLM proxy | ai-gateway |
|---|---|---|
| Identity | Virtual keys that somebody creates, hands out and rotates | The person's own token from the identity provider |
| A provider fails | The next provider refuses the encrypted reasoning of the first, and the session ends | The gateway converts what the next provider can't read, and the agent goes on |
| Retention | Nothing checks what a provider keeps of a prompt | A protected model is called only while the provider's API confirms zero data retention |
| Why a request went where it went | In the logs, if it is anywhere | A trace with every provider of the route and the reason it was called or passed over |
| Storage on the request path | Inference depends on the database that holds the keys | `serve` has no database login, and goes on for five minutes without Valkey |
| A typo in a configuration key | Ignored | The gateway doesn't start |
| A model without a price | Allowed unless a setting forbids it | Blocked. Only `price: free` says that a model costs nothing |
| A parameter one client must not send to one model | A duplicate deployment per model | One `drop` rule |

LiteLLM does things this gateway doesn't.
It reaches more providers than the five here, it has a response cache, and it has virtual keys for the tools that can use nothing else.
[Compatibility](../reference/compatibility.md#what-the-gateway-does-not-do) keeps that list, and [Move over from LiteLLM](../guides/deploy/migrate-from-litellm.md) says what a deployment has to change.
