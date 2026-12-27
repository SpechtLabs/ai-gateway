---
title: How a request travels
order: 10
icon: mdi:transit-connection-variant
---

Between the arrival of a request and the call to the provider, the gateway makes one round trip to Redis and does everything else in memory.
This page follows a request through every step and says what each step can refuse.

## The parts

One binary, `aigw`, runs in separate roles, and each role scales and fails on its own.

```mermaid
flowchart LR
  C[Claude Code, Codex, scripts] --> LB[Load balancer]
  LB --> S[serve, 3 or more]
  S --> P[Providers]
  S <--> R[(Redis or Valkey)]
  R --> W[worker, 2 or more]
  W --> PG[(Postgres)]
  W -- prices, proofs, limits --> R
  B[Browser, usage API] --> A[admin]
  A --> PG
  A --> R
```

- `serve` answers inference requests. It has no login for Postgres at all, so a slow usage query can't slow a prompt.
- `worker` copies usage events from Redis to Postgres, asks each provider what it stores, reloads the limits and policies, and settles the requests of replicas that died.
- `admin` serves the web UI and the usage API.
- `migrate` brings the database schema up to date before a new version starts, and ends.

A replica keeps nothing that can't be lost.
What a session needs is in Redis or sealed inside what the client sends back, so any replica can serve the next turn of any conversation.

## The steps

```mermaid
sequenceDiagram
  participant C as Client
  participant S as serve
  participant R as Redis
  participant P as Provider
  C->>S: POST /v1/messages
  Note over S: 1 verify the token<br/>2 read and scan the body<br/>3 resolve the model<br/>4 request policy<br/>5 model access<br/>6 route, retention, formats
  S->>R: 7 start
  R-->>S: budgets, upstream, slot
  Note over S: 8 secret scan<br/>9 translate, drop, convert
  S->>P: 10 call
  P-->>S: first byte
  S-->>C: stream
  S->>R: 11 settle
```

1. **Verify the token.** Signature, issuer, audience, expiry and age are checked against keys the replica holds in memory. A request under another host name than `server.publicURL` is refused before that, with status 421.
1. **Read the body.** The gateway finds the fields it needs, such as `model`, `stream` and the tools, without decoding the whole JSON document. A replica bounds the bodies it holds at once and answers 503 above that.
1. **Resolve the model.** A name that the models policy answers with `serve` becomes the model that answers. An auto model becomes a real one, chosen by the first request of the session and kept for all later ones, because another model would lose the cache and the reasoning.
1. **Evaluate the request policy.** A [Sigil](https://github.com/spechtlabs/sigil) policy sees the user's groups, the client and its version, the model, and the headers that can't carry a credential. It never sees the prompt. If the policy fails to evaluate, the request is refused: a broken rule must not open the gateway. The steps below ask policies of other kinds, and [the reference](../reference/policies.md#the-kinds) lists all eight.
1. **Check model access,** for the model and for every other model the request names, such as an advisor or a fallback. The access policy says which model groups the person has.
1. **Rule out upstreams.** The models policy names the upstreams of the model in order, with the requirements about retention and residency. Those that break a requirement are dropped, and so are those whose format the translation policy doesn't let the client's format reach. If none is left, the request ends here with a message that says why.
1. **Start.** One script in Redis checks whether the user is blocked, whether every matching budget has room and whether the user has a free slot, picks the upstream (the session's own first, then by order and free quota), reserves the quota and records the request as in flight. One round trip.
1. **Scan for secrets.** Only blocks of the conversation that weren't scanned before are searched, since a coding agent sends the whole history on every turn.
1. **Prepare the body.** If the upstream speaks the client's format, the original bytes go out with the model name replaced and the parameters dropped that a `drop` rule names. Otherwise the request is translated. Encrypted content the upstream can't read is converted, as described under [failover](failover.md#what-moves-and-what-is-lost).
1. **Call and stream.** The provider's bytes go to the client as they arrive. If the call fails before the first byte reached the client, the next upstream of the route is tried.
1. **Settle.** After the last byte, a second script charges the cost, frees the slot and appends the usage event, all at once.

Steps 1 to 6 touch nothing but memory, the evaluation of the policies included, with one exception: a request for an auto model asks Redis which real model its session got.
The gateway never asks Postgres or a provider's catalog while a request waits.
Prices, proofs, limits and blocked users reach each replica as one snapshot that the workers publish to Redis.

## Deciding is separate from acting

Steps 1 to 7 produce a decision as data: this user, this model, these upstreams in this order, for these reasons.
Steps 8 to 11 carry it out.

The split is what makes a [shadow run](../guides/rollout.md) possible.
A candidate version gets a copy of a request with the facts the live version used, runs the first half, and reports where it would have decided differently, without calling a provider and without charging anyone.

## What the gateway changes on the way

For a request in the format of its provider, close to nothing: the `model` field, the parameters a `drop` rule names, and `store: false` for OpenAI's formats.
The body is edited in place and never decoded and written again, so unknown fields, new beta features and the exact bytes of a cached prefix survive.
[The API reference](../reference/api.md#what-the-gateway-changes) has the full table.

A translated request keeps what both formats can express.
A lost optimisation, such as a cache hint, is dropped and named in the usage event; a lost meaning, such as a server tool the other side lacks, is a 400 that names the feature.

## Why a request went where it went

Every request that started keeps a trace of its way, next to its usage event: how the name the program sent became a model, what let the person use it, which rule routed it, each provider of the model in the order of its route with the reason it was called or left out, the reason and the file and line of each rule that decided, every call with what followed it, what the gateway changed, and the budgets it was held against.
The trace has names, numbers and codes, and nothing of the prompt or the answer.
It is bounded: 12 providers, 16 calls, 24 changes and 8 budgets.

`GET /api/v1/usage/events/{id}/decision` returns it, with the `requestId` of the event as the ID.
Everybody may open their own requests, and the viewer and admin roles every request.
A request that the gateway refused before it started has no usage event, because it cost nothing.
It keeps a short record all the same, under the request ID the error carried in `X-Aigw-Request-Id`, and the same address returns it: `refused` with the code of the refusal, how the name became a model, and for a request no provider may serve, every provider with its reason.
The record exists for refusals of somebody the gateway knows, so not for a request without a valid token, and it is kept for `store.keepRefusals`, 30 days by default.
A person who sends refused requests in a loop gets a record for the first six of each minute at each replica and a count for the rest.

`GET /api/v1/refusals` lists the records, the newest first, so nobody needs an ID to ask why: a person gets their own, and the viewer and admin roles get everybody's or one person's with `user`.
Each entry has `more`, the number of refusals that followed it in the same minute and got no record, and the list has `notListed`, their sum over the whole time asked for.
The count arrives after the minute has ended, so the newest entry can be short of it for up to a minute.
`aigw_refusal_records_dropped_total` counts the records that never reached Redis.
A request whose replica died is charged with an estimate and has no trace either.

Each reason is a code and a sentence.
A code never changes its meaning, so a program can rely on it.
The sentence is for people: the API fills in the numbers the decision was made on, such as the tokens a quota was at, and its wording can change.
The tables show each sentence in its general form.

### How the name became a model

| Code | What it says |
| --- | --- |
| `alias` | A rule answers the name with another model. |
| `alias_session` | The session keeps the model its name stood for when it started. |
| `auto_rule` | A rule of the automatic model picked the model, from the size of the request, its tools and its effort. |
| `auto_default` | No rule of the automatic model fit, so its default ran. |
| `auto_session` | The session keeps the model the automatic model picked for it earlier. |

### What let the person use it

| Code | What it says |
| --- | --- |
| `grant_rule` | A rule of the policy about access grants a model group that covers the model. |

### Which rule routed it

| Code | Sentence |
|---|---|
| `route_rule` | A rule of the policy about models says where the model runs, and in which order. |

### Why a provider was left out

| Code | What it says |
| --- | --- |
| `upstream_unavailable` | The gateway can't use this upstream right now: it has no credential or no client for it. |
| `residency` | The data has to stay in a region, and this upstream is somewhere else. |
| `retention_unproven` | Nothing proves the retention the request needs for this upstream right now. |
| `format_not_offered` | It can't take a request in this format. |
| `translation_not_allowed` | No rule of the policy about translation lets the request's format reach it. |
| `model_not_offered` | It doesn't offer a further model the request names. |
| `quota_full` | Its quota is used up to the mark at which it takes no more. |
| `breaker_open` | It is out after errors. |
| `failed_before` | It failed for this request already. |
| `session_elsewhere` | The session runs at another upstream, which comes first for it. |
| `not_needed` | An upstream before it answered. |

### Why a provider was called

| Code | What it says |
| --- | --- |
| `first_in_order` | It is the first upstream in order. |
| `session` | The session runs here, and moving it would lose the provider's cache. |
| `reads_content` | It can read the encrypted content of the request. |
| `quota_overflow` | The quota of the upstreams before it is used up. |
| `next_in_order` | It is the first upstream in order that isn't out. |
| `last_resort` | Every upstream is out after errors, and this one comes back first. Trying it beats refusing. |
| `failover` | The request moved here after another upstream failed. |

### What followed a call

| Code | What it says |
| --- | --- |
| `retry` | The same upstream was called again. |
| `reconvert` | The upstream refused encrypted content, so it was called again with all of it converted. |
| `simplified` | The upstream refused a part of the request, so it was called again without what only some providers take. |
| `moved_refused` | The upstream refused something another one may take, so the request moved there. |
| `moved` | The request moved to another upstream. |
| `stopped_final` | Another upstream would have answered the same, so the request ended here. |
| `stopped_no_failover` | This upstream has `failover: off`, so its answer went to the client as it was. |
| `stopped_nowhere` | No other upstream was left. |
| `client_left` | The client hung up. |

### What the gateway changed

| Code | What it says |
| --- | --- |
| `translated` | The request was translated into the format of the upstream, and the answer back. |
| `parameter_dropped` | A parameter was left out, because the upstream rejects it. |
| `betas_dropped` | Betas were left out, because the upstream doesn't know them. |
| `betas_moved` | Betas went into the body, where the upstream reads them. |
| `cache_points_added` | Cache points were added. |
| `default_max_output` | An output limit was set, because the upstream's format needs one. |
| `web_search_intercepted` | The gateway ran the web searches itself, because the upstream has no web search. |
| `web_search_only` | The client asked for web searches only. No upstream was needed. |
| `reasoning_opened` | Sealed reasoning was opened or replaced, because the upstream could not have read it. |
| `reasoning_sealed` | The reasoning in the answer was sealed, so that only this person's later requests can use it. |
| `secret_redacted` | A secret in the request was replaced before it left. |
| `state_unavailable` | The shared state did not answer, so this replica decided by itself. |

### Why the gateway refused it

| Code | What it says |
| --- | --- |
| `refused_model_access` | No rule of the policy about access grants the person a model group with the model. |
| `refused_policy` | A rule of the request policy refused it. |
| `refused_budget` | A budget is used up. |
| `refused_budget_model` | A budget has nothing for this model. |
| `refused_blocked` | An administrator blocked the account. |
| `refused_deactivated` | The identity provider disabled or removed the account. |
| `refused_not_provisioned` | The identity provider hasn't assigned the account to the gateway. |
| `refused_concurrency` | The person had too many requests running at once. |
| `refused_quota_full` | Every upstream of the model was at its quota. |
| `refused_no_upstream` | No upstream may serve this request, and each one says why. |
| `refused_secret` | The request held a secret, and the gateway is set to refuse those. |
| `refused_other` | The gateway refused the request. |

## Where the time goes

The targets are 5 ms at the median and 15 ms at the 99th percentile between the arrival of a request and the call to the provider, for same-format traffic.
`aigw_request_overhead_seconds` measures it in production, and `mise run loadtest` measures it against the local stack.

The body dominates.
A coding agent's request is often several hundred kilobytes, and one broad regular expression over it costs more than everything else together, which is why a secret detector has to start with a fixed prefix such as `AKIA`.
The request body is released once the first byte has reached the client, because failover is over at that point and an open stream would otherwise hold it for minutes.

## When a part fails

| What fails | What happens |
|---|---|
| A `serve` replica crashes | Its open streams break and the clients retry on another replica. A worker settles its requests after about 10 seconds, with an estimate |
| A `serve` replica shuts down | It reports not ready, takes no new requests, and finishes its streams for up to `server.drainTimeout` |
| A worker crashes | Another worker takes over its events after about 10 seconds |
| All workers are down | Inference goes on and events wait in Redis. Proofs of zero data retention expire after 10 minutes, which stops the models that need one |
| Postgres is down | Inference goes on, events wait in Redis, and the web UI shows no usage |
| Redis is down | Requests go on for 5 minutes with the last numbers each replica saw, then stop. See [budgets](budgets.md#when-redis-is-away) |
| A provider fails | The request moves to the next upstream before the first byte. See [failover](failover.md) |

The direction is the same in every row: when the gateway can't know whether a rule holds, it refuses.
