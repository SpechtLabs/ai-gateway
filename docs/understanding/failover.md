---
title: How failover keeps a session alive
order: 30
icon: mdi:swap-horizontal
---

Sending one request to a second provider is easy.
Sending the tenth turn of a coding session there is hard, because the conversation carries content that only the first provider can read.
This page explains that problem, what the gateway does about it, and what a move still costs.

::: warning Proven with mock providers only
The local stack moves a Codex session between two mock providers that refuse each other's encrypted content, with tool calls and a compacted history.
Whether real providers accept a converted session is an open test, S1 in [the plan](../plan.md#open-facts).
:::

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
- The key matters. A replica that lacks the key can't read what another replica sealed, which is why [a new key goes out in two rollouts](../guides/operate.md#replace-the-sealing-key), and a lost key loses compacted conversations.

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

Failover ends with the first byte that reaches the client.
A provider that is overloaded often answers with status 200 and an error as the first event; the gateway reads the start of every stream before it passes anything on, so that case still moves.

The numbers come from `failover` in the configuration:

| Kind of error | Retries at the same upstream | Errors in a row that take it out |
|---|---|---|
| Rate limit (429) | 1 | 5 |
| Server error or broken connection | 1 | 3 |
| Timeout | 0 | 2 |
| Refused login | 0 | 1 |

An upstream that is out stays out for `openFor`, two minutes by default, per model.
It still serves as the last resort, because trying a doubtful upstream beats refusing.
`aigw_failovers_total` counts each move with `from`, `to` and `reason`, and the log line `request moves to another upstream` names the request.

An upstream with `failover: off` sends its errors straight to the client.

## What moves and what is lost

Right before a request leaves, every encrypted value in it has to come from the upstream that is about to receive it.
For each one that doesn't, the gateway does this:

| Item | What the gateway does | What is lost |
|---|---|---|
| Reasoning | Removes the encrypted part and keeps the summary text, if there is one | The model reasons again for that turn |
| Compaction | Replaces it with a plain summary | Some detail of the earlier conversation |
| Message between agents | Replaces it with a note that the message was lost | The agent has to ask again |

The gateway looks for the field at any depth and in item types it has never seen, since a new item type must not be the one that strands a session.

**Compaction needs preparation.**
A plain summary can't be written at the moment of failover, because the provider that could read the compaction is the one that just failed.
So the gateway writes one at every compaction of a GPT model, with one extra model call, and seals it into the same envelope as the provider's item.
The client carries both.
The extra call is charged to the user, and it happens even when a route has one upstream today, because a later change of provider would otherwise strand every compacted session.
If the summary call fails, the compaction still goes through; a later failover of that session then ends with `This session was compacted by a provider that can't be used right now`.

**Messages between agents can stay readable.**
Codex asks the provider to encrypt the messages it passes between agents.
By default the gateway takes that request out, so those messages are plain text and move with the session.
`failover.encryptedAgentMessages: true` keeps them encrypted, at the price of a gap in the history after a move.

**A second chance.**
If an upstream still refuses the content, the gateway converts everything encrypted in the request and tries once more.
`aigw_encrypted_content_rejected_total` counts these, and anything above zero deserves a look: it means the check before sending missed something.

After a move the session stays on the new upstream until that one fails.
There is no bouncing back, since every bounce would cost the cache again.

## Claude is different

Claude's thinking blocks are signed and pass through unchanged; the gateway never edits them.
When Codex talks to Claude through translation, the original block travels inside the sealed envelope of a Responses reasoning item and is unpacked on the next turn, so Claude gets back exactly what it wrote.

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
`newSessionsUntil` and `runningSessionsUntil` set the two marks.

Other users of the same provider account don't appear in the gateway's count.
If a provider answers 429 although the pool looks free, the gateway lowers its idea of the limit and raises it again over the next ten minutes.
`aigw_quota_used_ratio` shows each pool against the limit the gateway trusts right now.

When every upstream of a route is full, the client gets a 429 with `Retry-After`.

## Models that must not move

A data policy with `retention: none` narrows a route to the upstreams that prove they store nothing.
If the only such upstream fails, the request fails with it.
The gateway never falls back to an upstream without proof, and never to another model: [the answer is a 403](../guides/troubleshooting.md#status-403-refused-by-a-rule) that says the prompt was not sent.
