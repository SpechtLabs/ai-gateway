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
  Note over S: 1 verify the token<br/>2 read and scan the body<br/>3 resolve alias or auto model<br/>4 request policy<br/>5 model access<br/>6 retention and residency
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
1. **Resolve the model.** An alias becomes the model behind it. An auto model becomes a real one, chosen by the first request of the session and kept for all later ones, because another model would lose the cache and the reasoning.
1. **Evaluate the request policy.** A [Sigil](https://github.com/spechtlabs/sigil) policy sees the user's groups, the client and its version, the model, and the headers that can't carry a credential. It never sees the prompt. If the policy fails to evaluate, the request is refused: a broken rule must not open the gateway.
1. **Check model access,** for the model and for every other model the request names, such as an advisor or a fallback.
1. **Rule out upstreams.** Of the upstreams in the model's route, those that break a retention or residency rule are dropped, and so are those that can't take the request's format where no translation exists. If none is left, the request ends here with a message that says why.
1. **Start.** One script in Redis checks whether the user is blocked, whether every matching budget has room and whether the user has a free slot, picks the upstream (the session's own first, then by order and free quota), reserves the quota and records the request as in flight. One round trip.
1. **Scan for secrets.** Only blocks of the conversation that weren't scanned before are searched, since a coding agent sends the whole history on every turn.
1. **Prepare the body.** If the upstream speaks the client's format, the original bytes go out with the model name replaced and the configured parameters dropped. Otherwise the request is translated. Encrypted content the upstream can't read is converted, as described under [failover](failover.md#what-moves-and-what-is-lost).
1. **Call and stream.** The provider's bytes go to the client as they arrive. If the call fails before the first byte reached the client, the next upstream of the route is tried.
1. **Settle.** After the last byte, a second script charges the cost, frees the slot and appends the usage event, all at once.

Steps 1 to 6 touch nothing but memory, with one exception: a request for an auto model asks Redis which real model its session got.
The gateway never asks Postgres or a provider's catalog while a request waits.
Prices, proofs, limits and blocked users reach each replica as one snapshot that the workers publish to Redis.

## Deciding is separate from acting

Steps 1 to 7 produce a decision as data: this user, this model, these upstreams in this order, for these reasons.
Steps 8 to 11 carry it out.

The split is what makes a [shadow run](../guides/rollout.md) possible.
A candidate version gets a copy of a request with the facts the live version used, runs the first half, and reports where it would have decided differently, without calling a provider and without charging anyone.

## What the gateway changes on the way

For a request in the format of its provider, close to nothing: the `model` field, the parameters under `dropParams`, and `store: false` for OpenAI's formats.
The body is edited in place and never decoded and written again, so unknown fields, new beta features and the exact bytes of a cached prefix survive.
[The API reference](../reference/api.md#what-the-gateway-changes) has the full table.

A translated request keeps what both formats can express.
A lost optimisation, such as a cache hint, is dropped and named in the usage event; a lost meaning, such as a server tool the other side lacks, is a 400 that names the feature.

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
