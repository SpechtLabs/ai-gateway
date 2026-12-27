---
title: How failover keeps a session alive
icon: mdi:swap-horizontal
---

Sending one request to a second provider is easy.
Sending the tenth turn of a coding session there is hard, because the conversation carries content that only the first provider can read.
This page explains that problem, what the gateway does about it, and what a move still costs.
It builds on [How a request travels](request-path.md), which says where in a request an upstream is chosen.

## The problem: content that belongs to one provider

Models that reason return part of their reasoning encrypted.
The client can't read it; it sends the value back on the next turn so that the model can continue where it stopped.
OpenAI's Responses format calls the field `encrypted_content`, and it appears in three places a coding agent depends on:

- reasoning items,
- compaction items, which replace the earlier conversation once it grew too long,
- messages between an agent and its sub-agents.

A second provider answers such a value with a 400, even for the same model.
After a failover without preparation, every running session fails on its next turn, and a session whose history was compacted fails for good, since the compaction item is the only copy of what came before.

No gateway can make this lossless.
It can keep the session working.

## Sealing

The gateway wraps every encrypted value it returns in an envelope of its own, encrypted with a key from `sealing.keys`.
The envelope records which upstream produced the value and which user it was produced for.
The client treats the field as opaque anyway and sends it back unchanged, so the gateway learns the origin of every item on the next turn without storing anything.

Three consequences:

- A value from another user is refused. Nobody can paste someone else's conversation into their own session.
- A value without the envelope has an unknown origin and counts as foreign. That covers sessions that began at another gateway.
- The key matters. A replica that lacks the key can't read what another replica sealed, which is why [a new key goes out in two rollouts](../guides/operate/maintain.md), and a lost key loses compacted conversations.

A route with more than one upstream needs a sealing key, and `aigw config validate` says so.

## Staying put

A session stays on its upstream while that upstream is healthy.
The start script reads the session's record in Redis and tries that upstream first, whatever the order in the route says.
This protects more than the reasoning: the provider's prompt cache lives there too, and a coding session without cache hits can cost several times as much.

A single failed request fails over alone.
The session moves only when its upstream is being skipped, so one 429 doesn't cost every running session its cache.

Sessions are recognised by the headers the clients send, such as `X-Claude-Code-Session-Id`, and otherwise by a hash of how the conversation starts.
The key always includes the user.

## When a request moves

```mermaid
flowchart TD
  A[Call the upstream] --> B{Answer?}
  B -- good --> S[Stream to the client]
  B -- "429, 5xx, timeout,<br/>broken connection" --> R{Retries left<br/>at this upstream?}
  R -- yes --> A
  R -- no --> N{Another upstream<br/>in the route?}
  N -- yes --> C[Convert what it can't read] --> A
  N -- no --> E[502 or 504 to the client]
  B -- "other 4xx" --> P[Pass the provider's error on]
```

A 429, a 5xx, a failed connection and a missing first byte move a request to the next upstream.
Other 4xx answers don't: the request is wrong, and another provider would say the same.
A provider's 401, 402, 403 or 404 is about the gateway's own login or setup, never the user's, so it counts as a failure of the upstream and the client gets a 502 if nothing else answers.

The status doesn't always say whose fault an error is, so the gateway also reads the name that the provider gives it:

| The provider says | It counts as |
|---|---|
| 409, 424, 425 | Server error. Bedrock answers 424 when the model failed behind it, and the vendors' own SDKs retry a 409. |
| `ThrottlingException`, `ModelNotReadyException` or `ServiceQuotaExceededException` in `X-Amzn-Errortype`, whatever the status | Rate limit |
| `ModelTimeoutException` | Timeout |
| `overloaded_error`, `api_error` or `server_error` in the body of a 400 | Server error |
| A 400 that says the model needs an inference profile, that the model ID is invalid, or that the deployment doesn't have this API | Refused login. The upstream is set up wrongly, and the client couldn't change that. |

How long to wait comes from `retry-after-ms`, `x-ms-retry-after-ms` or `Retry-After`, as seconds or as a date.
A wait of up to two seconds is spent at the same upstream; with a longer one, the next upstream is faster.

When no upstream answers and the last one sent an error of its own, the client gets that error with the same status.
Bedrock words some errors as `{"message": …}` and a load balancer sends HTML, and the SDKs of Anthropic and OpenAI show nothing of either.
The gateway rewrites those into the error shape of the client's format and keeps the provider's message.

Failover ends with the first byte that reaches the client.
A provider that is overloaded often answers with status 200 and an error as the first event; the gateway reads the start of every answer before it passes anything on, so that case still moves.
It knows the error in each format: Anthropic's `error` event, `response.failed` in a Responses stream, and a Chat Completions chunk with an `error` where the choices should be.
An answer with status 200 and not a single byte in it moves too, and nobody is charged for it.

The numbers come from `failover` in the configuration:

| Kind of error | Retries at the same upstream | Errors in a row that take it out |
|---|---|---|
| Rate limit (429) | 1 | 5 |
| Server error or broken connection | 1 | 3 |
| Timeout | 0 | 2 |
| Refused login | 0 | 1 |

An upstream that is out stays out for `openFor`, two minutes by default, per model.
It still serves as the last resort, because trying a doubtful upstream beats refusing.

Nothing probes an upstream that is out.
When `openFor` is over, the next requests for that model go there again as if nothing had happened, all of them and not one test request first.
If the provider is still down, they fail, move on as before, and take the model out again after the same number of errors.
That costs each of those requests one failed call, and it needs no second kind of traffic that a provider could treat differently from the real one.

The history in `GET /api/v1/health` says what really happened, and not what the timer assumed.
A break has `openedAt`, and `until` for the end of the pause.
It gets `closedAt` only when a request was answered there again; an answer to a request that began before the model was taken out doesn't count.
A model that is taken out again before that is still in the same break: the row keeps its `openedAt`, `until` moves on, and `failures` adds up.
So a row without `closedAt` whose `until` has passed means that nobody has asked for the model since, or that the first request is still running.
`aigw_failovers_total` counts each move with `from`, `to` and `reason`, and the log line `request moves to another upstream` names the request.
The [trace of a request](request-path.md#why-a-request-went-where-it-went) says for each upstream why it was called or passed over.

An upstream with `failover: off` sends its errors straight to the client.
Its failures show up in the health view and never pause it: with nowhere else to send a request, a pause would only replace the provider's answer with the gateway's.

## Parameters a model refuses

Coding agents send a reasoning effort with every request, whatever the model.
A model that doesn't reason refuses such a request, and the person would have to change a setting of their agent for one model.
So the gateway leaves the effort out for a model that doesn't reason: `reasoning` and the request for encrypted reasoning in `include` for Responses, `reasoning_effort` for Chat Completions, `thinking` and `output_config.effort` for Messages.
The client isn't told, as with LiteLLM's `drop_params`; the log line of the request lists the names of what went in `dropped`, and its span has them in `aigw.dropped`.

Whether a model reasons is decided per upstream and model, because the same name can be one model here and another there.
`capabilities.reasoning` in the upstream's model entry says it.
Without it the answer comes from the lock file: `aigw config resolve` reads what Anthropic's model list and Vercel's model list say about each model, and records where each fact came from.
A model that neither describes keeps its effort, and the provider answers. Its 400 is better than a request the gateway changed on a guess.
The one model family the gateway names itself is GPT-4.1, whose own page calls it non-reasoning.
A model the gateway is wrong about answers with the provider's own 400, which names the parameter, and `capabilities.reasoning: false` or a [`drop` rule](../guides/policies/translation.md) settles it.

OpenAI's models go one step further, because they name the parameter they refuse in the error itself, as `unsupported_parameter` or `unsupported_value` with `param`.
After such an answer from a Responses or Chat Completions upstream, the gateway calls the same upstream once more without that parameter, for at most three parameters per request, and leaves it out for that model for the next hour.
`max_tokens` isn't lost that way: it moves to `max_completion_tokens`.
A path into the conversation, and anything the request can't do without, such as `input` or `tools`, is never left out.

## When a model declines to answer

Claude declines some requests without an error: the status is 200, the answer is empty, and `stop_reason` is `refusal`.
A request can list up to three models to ask then, in [`fallbacks`](https://platform.claude.com/docs/en/build-with-claude/refusals-and-fallback/server-side-fallback).
Every model in that list goes through the same access rules as the first; `fallbacks: "default"`, which lets the provider choose, is refused.
This is something else than the failover on this page: a refusal is an answer, and no other upstream is asked for the same model.

Anthropic's own API asks the next model by itself.
The usage event then names the model that wrote the answer in `model`, and what the client sent stays in `requestedModel`.
Each part of the answer costs what its own model costs: the tokens the first model used before it declined at its price, the rest at the fallback's.

Bedrock, Foundry and every other upstream answer with the refusal, and Bedrock refuses the beta that goes with the list.
There the gateway takes the list out of the call and asks the models itself.
The client gets the same answer as from Anthropic: a `fallback` block for each handover in front of the content, the model's answer, and `usage.iterations` with what each attempt used.
When every model declines, the client gets the last refusal, and when a fallback model can't be asked or fails, the refusal that came before it.

Each model the gateway asks is a request of its own.
It passes the rules, budgets and routes again, starts from the original request with the settings of its entry (`max_tokens`, `thinking`, `output_config` and `speed`), and has its own usage event at its own model's price.
The answer's `X-Aigw-Request-Id` is the first request's, and `X-Aigw-Fallback-Request-Id` lists the others in their order.

The gateway holds an answer back until it knows whether the model declined.
For a stream that is the first block of content, so the events before it, which are the start of the message and pings, reach the client a moment later than without a list.
A model that declines after it began to write is not followed by another one: what the client already has can't be taken back, and Anthropic's SDKs do the same.
An answer that isn't a stream is replaced whenever it is a refusal.
A request in Anthropic's format that goes to a model of another vendor has no fallback, since those models don't decline this way.

## When a provider refuses what the vendor allows

A 400 usually means that the request itself is wrong, and then every provider says the same.
So it ends the request, and the client gets the provider's own words.

Providers that resell a model have rules of their own, though.
Bedrock, for one, refuses the ID that Claude Code sends in `metadata`, and it has no advisor tool.
The gateway handles these in three steps:

1. **It leaves out what an upstream is known not to take**: that metadata, the advisor, web fetch on Bedrock, and betas of features the provider doesn't have. Web search is not among them: [the gateway runs it](web-search.md). Only where no search service is configured does the tool go, and a request for nothing but a search is refused, because its answer would be made up.
2. **It tries once more without the parts nobody has seen the provider accept**, if the provider still complains about a beta, a field, a tool type or the metadata. The gateway remembers for an hour what was refused, so later requests go out right the first time.
3. **It moves the request to the next upstream** if that didn't help. The refusal doesn't count as a failure of the first one.

A request that is too large for one provider moves the same way, since Bedrock takes about 20 MB and Anthropic's own API 128 MB.

Some differences can be translated, and then nothing is lost:

| The client sends | The upstream | What goes out |
|---|---|---|
| `cache_control` at the top of the request, which asks Anthropic to place the cache markers | Bedrock's runtime endpoint, which answers that field with a 400 | The markers themselves, with the lifetime the client chose: on the last tool, the end of the system prompt and the last two turns of the user. A request that also sets markers of its own keeps exactly those. |
| A web search newer than `web_search_20250305` | Claude on Foundry, which runs only that version | The first version, if the tool sets nothing that only a later one has |
| `Anthropic-Version: 2026-10-21`, the default of the current SDKs | Claude 4.6 or older on Bedrock | `2023-06-01` |
| Several system blocks | A model behind Chat Completions | One system message. Many open models refuse a second. |

Counting tokens for a model on Bedrock goes to the mantle endpoint, which names the models without their date and reads the betas from the header, so the gateway rewrites both.
A count that fails is recorded and never pauses the model, because it says nothing about whether the model answers.

The decision of a request names what was left out and what was refused, but never repeats the provider's message, since that can contain parts of the prompt.

## What moves and what is lost

Right before a request leaves, every encrypted value in it has to come from the upstream that is about to receive it.
For each one that doesn't, the gateway does this:

| Item | What the gateway does | What is lost |
|---|---|---|
| Reasoning | Removes the encrypted part and keeps the summary text, if there is one | The model reasons again for that turn |
| Results of [a search by the gateway](web-search.md) | Nothing, they are readable everywhere | Nothing |
| Compaction | Replaces it with a plain summary | Some detail of the earlier conversation |
| Message between agents | Replaces it with a note that the message was lost | The agent has to ask again |

The gateway looks for the field at any depth and in item types it has never seen, since a new item type must not be the one that strands a session.

**Compaction needs preparation.**
A plain summary can't be written at the moment of failover, because the provider that could read the compaction is the one that just failed.
So the gateway writes one at every compaction of a GPT model, with one extra model call, and seals it into the same envelope as the provider's item.
The client carries both.
The extra call is charged to the user, and it happens even when a route has one upstream today, because a later change of provider would otherwise strand every compacted session.
If the summary call fails, the compaction still goes through; a later failover of that session then ends with `This session was compacted by a provider that can't be used right now`.

**Messages between agents can stay readable, except with GPT.**
Codex asks the provider to encrypt the messages it passes between agents.
GPT insists on it: it knows Codex's tools for these messages and refuses any other definition of them.
A GPT session therefore keeps them encrypted, and has a gap in its history after a move to another provider.
For every other model the gateway takes the request for encryption out, so the messages are plain text and move with the session.
`failover.encryptedAgentMessages: true` keeps them encrypted there as well.

**A second chance.**
If an upstream still refuses the content, the gateway converts everything encrypted in the request and tries once more.
`aigw_encrypted_content_rejected_total` counts these, and anything above zero deserves a look: it means the check before sending missed something.

After a move the session stays on the new upstream until that one fails.
There is no bouncing back, since every bounce would cost the cache again.

## Claude is different

Claude's thinking blocks are signed and pass through unchanged; the gateway never edits them.
When Codex talks to Claude through [translation](translation.md), the original block travels inside the sealed envelope of a Responses reasoning item and is unpacked on the next turn, so Claude gets back exactly what it wrote.

## Models that show their reasoning

Kimi, GLM, DeepSeek and others return their reasoning as plain text in a field of Chat Completions, mostly `reasoning_content`.
They expect it back with the next request.
Without it they forget after every tool call what they were about to do, and [DeepSeek refuses the request](https://api-docs.deepseek.com/guides/thinking_mode/).

Claude Code sees this text as thinking and Codex as a reasoning summary, each with a sealed signature.
On the next turn the model gets it back in the field it came in.
After a move to another provider it doesn't, because Claude and GPT accept no reasoning but their own.

## Filling a quota without hitting it

Some models have a large quota at one provider and a small one at another.
Waiting for the 429 is too late, because by then a running session has lost a turn.
With `quota: { source: auto }` on an upstream, the gateway keeps its own count of tokens per minute, per model, shared by all replicas, and follows the provider's rules for it: Bedrock deducts the input plus the output limit when a request starts and weights output tokens, Foundry counts what was used.

New sessions move first, because they have nothing to lose:

| The pool is filled to | New sessions | Running sessions |
|---|---|---|
| Under 80% | Stay on the first upstream | Stay |
| 80% to 95% | Go to the next upstream | Stay |
| Over 95% | Go to the next upstream | Move, with the conversion above |

New sessions come back once the pool has dropped ten points below the mark.
`newSessionsUntil` and `runningSessionsUntil` of the upstream set the two marks, and a step of a route can set the first for itself: `Step(upstream: "bedrock", until: 80)`.

Other users of the same provider account don't appear in the gateway's count.
If a provider answers 429 although the pool looks free, the gateway lowers its idea of the limit and raises it again over the next ten minutes.
`aigw_quota_used_ratio` shows each pool against the limit the gateway trusts right now.

When every upstream of a route is full, the client gets a 429 with `Retry-After`.

## Models that must not move

A route or a `require` rule with `retention: none` narrows a route to the upstreams that [prove they store nothing](data.md#zero-data-retention).
If the only such upstream fails, the request fails with it.
The gateway never falls back to an upstream without proof, and never to another model: [the answer is a 403](../reference/errors.md) that says the prompt was not sent.

## Failures seen in other gateways

The gateway was checked against the bug reports of other gateways.
Most rows of that list are a test now, and the comment above such a test starts with what went wrong elsewhere.
The ones below have no test of their own, because the thing that broke elsewhere doesn't exist here.

| Elsewhere | Why not here |
|---|---|
| A zero-cost model is blocked by a used-up budget, and the fix lets a paid fallback overspend | A budget covers models by name and doesn't look at prices, so a used-up budget stops every model in its groups. A model that should stay usable goes into a group the budget doesn't list. A fallback named in the request is paid from the budgets of the model that was asked, and can overspend them by one request at most, as any request can |
| Giving a budget a window leaves the lifetime spend in place | Every budget has a window; there is no lifetime spend. A window is counted from its start, so a budget that gets another window starts at zero, and the old window keeps what was charged to it |
| A 429 inside a stream spins one CPU forever | Nothing is tried again after the first byte reached the client. The error event passes through and the request ends |
| One client's 429 cools the deployment for everyone | A 429 that the gateway answers itself, for a budget or a limit, is not a failure of an upstream. A provider's 429 is about the gateway's account, which everyone shares, and takes out that one model at that one upstream |
| More than 200 groups in a token are replaced by a link | Groups come from the `roles` claim, which holds the app roles of this application only and is never replaced by a link |
| Every request waits while the signing keys are fetched again | Tokens signed with a known key are checked from memory. Only a token with an unknown key ID waits, and all of those share one fetch, at most every 10 seconds. Once an hour one request waits for a fresh look at the keys, and the others go on with the old ones |
| The spend queue backs up without a limit | That holds here too, on purpose: the stream of usage events has no cap, because a cap would drop charges. `aigw_events_pending` and `aigw_events_oldest_seconds` show the backlog, and the worker warns after five minutes |
| The reset path deadlocks | No job resets budgets. A window is part of the key, and old keys expire by themselves |
| Template injection, `eval`, a hand-made sandbox | Nothing in a request is rendered as a template or run. Policies are compiled when they are loaded, see facts about the request and never its text, and a policy that doesn't compile keeps the last good one in place |
| Prompts went unscanned for a while and nobody was told | The scanner is code inside the gateway, with no service that can be away. A scan that hits its time limit adds the finding `scan_incomplete` to the usage event, and a policy that fails stops the request with a 503 |
| A 300-second timeout cuts long reasoning | The wait for the first byte is ten minutes by default and can be set per upstream; silence inside a stream is cut after two minutes, which is longer than the pauses between a provider's pings |
| The start hangs | A replica doesn't wait for Redis or a provider to start. It serves `/readyz` at once, says "not ready" until it holds a lease in Redis, and asks again every few seconds |
| Trace context isn't passed on | True here, on purpose. A `traceparent` from a client isn't joined, because anybody could put their requests into somebody else's traces, and no header but `Anthropic-Version` and `Anthropic-Beta` goes to a provider. The request ID in `X-Aigw-Request-Id` links the sides |
