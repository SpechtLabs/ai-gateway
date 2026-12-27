---
title: How a request travels
icon: mdi:transit-connection-variant
---

Between the arrival of a request and the call to the provider, the gateway makes one round trip to Redis and does everything else in memory.
This page follows a request through every step and says what each step can refuse.

## The parts

One binary, `aigw`, runs in separate roles.
`serve` answers inference requests and is the only role on this page; `worker` and `admin` do everything that can wait or needs the database.
[The parts and what each one does](architecture.md) describes all of them, with what each holds and why they are split.

A replica of `serve` keeps nothing that can't be lost.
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

1. **Verify the token.** Signature, issuer, audience, expiry and age are checked against keys the replica holds in memory, as [Sign-in without API keys](sign-in.md) describes. A request under another host name than `server.publicURL` is refused before that, with status 421.
1. **Read the body.** The gateway finds the fields it needs, such as `model`, `stream` and the tools, without decoding the whole JSON document. A replica bounds the bodies it holds at once and answers 503 above that.
1. **Resolve the model.** A name that the models policy answers with `serve` becomes the model that answers. A session keeps the model its name stood for when it started, because another model would lose the cache and the reasoning.
1. **Evaluate the request policy.** A [Sigil](https://github.com/spechtlabs/sigil) policy sees the user's groups, the client and its version, the model, and the headers that can't carry a credential. It never sees the prompt. If the policy fails to evaluate, the request is refused: a broken rule must not open the gateway. The steps below ask policies of other kinds, and [Rules and inventory](policies.md) explains why there are eight kinds, and [the reference](../reference/policies/index.md#the-kinds) lists them.
1. **Check model access,** for the model and for every other model the request names, such as an advisor or a fallback. The access policy says which model groups the person has.
1. **Rule out upstreams.** The models policy names the upstreams of the model in order, with the requirements about retention and residency. Those that break a requirement are dropped, and so are those whose format the translation policy doesn't let the client's format reach. If none is left, the request ends here with a message that says why.
1. **Start.** One script in Redis checks whether the user is blocked, whether every matching budget has room and whether the user has a free slot, picks the upstream (the session's own first, then by order and free quota), reserves the quota and records the request as in flight. One round trip.
1. **Scan for secrets.** Only blocks of the conversation that weren't scanned before are searched, since a coding agent sends the whole history on every turn.
1. **Prepare the body.** If the upstream speaks the client's format, the original bytes go out with the model name replaced and the parameters dropped that a `drop` rule names. Otherwise the request is translated. Encrypted content the upstream can't read is converted, as described under [failover](failover.md#what-moves-and-what-is-lost).
1. **Call and stream.** The provider's bytes go to the client as they arrive. If the call fails before the first byte reached the client, the next upstream of the route is tried.
1. **Settle.** After the last byte, a second script charges the cost, frees the slot and appends the usage event, all at once.

Steps 1 to 6 touch nothing but memory, the evaluation of the policies included, with one exception: a request for a name that a `serve` rule answers asks Redis which model its session got.
The gateway never asks Postgres or a provider's catalog while a request waits.
Prices, proofs, limits and blocked users reach each replica as one snapshot that the workers publish to Redis.

## Deciding is separate from acting

Steps 1 to 7 produce a decision as data: this user, this model, these upstreams in this order, for these reasons.
Steps 8 to 11 carry it out.

The split is what makes a [shadow run](../guides/deploy/rollout.md) possible.
A candidate version gets a copy of a request with the facts the live version used, runs the first half, and reports where it would have decided differently, without calling a provider and without charging anyone.

## What the gateway changes on the way

For a request in the format of its provider, close to nothing: the `model` field, the parameters a `drop` rule names, and `store: false` for OpenAI's formats.
The body is edited in place and never decoded and written again, so unknown fields, new beta features and the exact bytes of a cached prefix survive.
[The API reference](../reference/api.md#what-the-gateway-changes) has the full table.

A translated request keeps what both formats can express, as [Translating between API formats](translation.md) explains.
A lost optimisation, such as a cache hint, is dropped and named in the usage event; a lost meaning, such as a server tool the other side lacks, is a 400 that names the feature.

## Why a request went where it went

A gateway that routes, fails over and translates has to be able to say afterwards what it did, or every surprise becomes a search through logs.
So every request that started keeps a trace of its way, next to its usage event: how the name the program sent became a model, what let the person use it, which rule routed it, each provider of the model in the order of its route with the reason it was called or left out, the reason and the file and line of each rule that decided, every call with what followed it, what the gateway changed, and the budgets it was held against.
The trace has names, numbers and codes, and nothing of the prompt or the answer.
It is bounded, so that a request with many failures can't grow its event: 12 providers, 16 calls, 24 changes and 8 budgets.

Each reason is a code and a sentence.
A code never changes its meaning, so a program can rely on it.
The sentence is for people: the API fills in the numbers the decision was made on, such as the tokens a quota was at, and its wording can change.
A provider that was passed over because its quota was nearly full looks like this in a trace:

```json
{
  "upstream": "bedrock",
  "outcome": "skipped",
  "reason": {
    "code": "quota_full",
    "sentence": "Its quota is at 1910000 of 2000000 tokens a minute, and with this request it would pass the mark of 95%."
  }
}
```

[Trace codes](../reference/trace-codes.md) lists every code with its sentence, the fields of a trace, and the addresses and commands that return one.

A request whose replica died is charged with an estimate and has no trace.

### Why the gateway refused it

A request that the gateway refused before it started has no usage event, because it cost nothing.
The person who sent it still wants to know why, and so does whoever they ask.
So it keeps a short record all the same, under the request ID the error carried in `X-Aigw-Request-Id`: `refused` with the code of the refusal, how the name became a model, and for a request no provider may serve, every provider with its reason.

The record exists for refusals of somebody the gateway knows, so not for a request without a valid token, and it is kept for `store.keepRefusals`, 30 days by default.
A person who sends refused requests in a loop gets a record for the first six of each minute at each replica and a count for the rest, which keeps a broken script from filling the store.
The list of these records needs no ID to ask why: a person gets their own, and the viewer and admin roles get everybody's.
[The record of a refused request](../reference/trace-codes.md#the-record-of-a-refused-request) has the fields and the limits, and [Find out why a request was refused](../guides/use/refused-request.md) is the guide.

## Where the time goes

The targets are 5 ms at the median and 15 ms at the 99th percentile between the arrival of a request and the call to the provider, for same-format traffic.
`aigw_request_overhead_seconds` measures it in production, and `mise run loadtest` measures it against the local stack.

The body dominates.
A coding agent's request is often several hundred kilobytes, and one broad regular expression over it costs more than everything else together, which is why a secret detector has to start with a fixed prefix such as `AKIA`.
The request body is released once the first byte has reached the client, because failover is over at that point and an open stream would otherwise hold it for minutes.

## When a part fails

A crashed replica breaks its own streams and nothing else, a provider that fails before the first byte costs the client nothing, and Redis may be away for five minutes.
[What keeps working when a part is away](architecture.md#what-keeps-working-when-a-part-is-away) goes through each part.
The direction is the same in every case: when the gateway can't know whether a rule holds, it refuses.
