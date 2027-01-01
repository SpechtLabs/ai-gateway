---
title: What is logged and what never is
icon: mdi:shield-lock
---

A gateway sees every prompt of an organization, which makes it the first place an auditor asks about.
The short answer: the gateway records who asked which model for how many tokens at what cost, and it doesn't record what was said.
This page gives the long answer, store by store.
[The parts and what each one does](architecture.md) says what the stores are for, and [The database](database.md) how Postgres is laid out.

## Where data goes

```mermaid
flowchart LR
  subgraph Request
    M["Metadata: user, model,<br/>tokens, cost, status"]
    X["Content: prompt, answer,<br/>tool arguments"]
  end
  M --> L[Logs]
  M --> T[Traces]
  M --> N[Metrics, without the user]
  M --> R[(Redis)] --> PG[(Postgres)]
  X --> P[The provider]
  X -. "only with telemetry.content<br/>redacted or full" .-> T
```

Content travels to the provider and back to the client, through the memory of one replica.
The request body is released once the first byte of the answer has reached the client.
Nothing else in the gateway holds it.

## What each store holds

| Store | Holds | Never holds |
|---|---|---|
| Logs | One line per request: request ID, user ID and name, groups, client and version, session, model, upstream, the provider's request ID, status, tokens, cost, time to first byte, the names of dropped parameters, and what policies and secret detection reported | Prompts, answers, tool arguments, credentials of any kind, the values of dropped parameters |
| Traces | The same facts as span attributes under `aigw.*`, with spans for each call to a provider and each search | Content, unless you set `telemetry.content` |
| Metrics | Counts by model, upstream, status and program | Any user, session or request ID |
| Redis | Spend per person and window, sessions with their upstream, quota pools, usage events and the reasons of refused requests until a worker stored them | Content, unless you set `store.content`: then the sealed content of the last thousand requests waits there for a worker |
| Postgres | Users with their display name, usage events, why a request was refused, sessions, hourly and daily totals, grants, blocks, prices, the audit log, shadow reports, and the last valid limits and policies | Content, unless you set `store.content`, and then only sealed |

The log also names people.
That is why sending it away is a choice of its own: logs go to stderr, and leave through OTLP only with `OTEL_LOGS_EXPORTER=otlp`.

Metrics carry no user for a second reason.
Thousands of label values would overload the metrics store, and the usage API answers the question per person anyway.

A secret that detection finds is reported as the name of its detector and the place it sat in, such as `github-token` and the field of the request body.
The value appears nowhere, and a policy never sees it either.

Usage events stay for `store.keepEvents`, 400 days by default.
The record of a refused request, which has codes, names and numbers and nothing of the prompt, stays for `store.keepRefusals`, 30 days by default.
The record of a call of [an MCP tool](mcp-gateway.md#what-is-recorded) says who called which tool and what the gateway decided, never what the call carried or returned, and stays for `mcp.keepCalls`, 90 days by default.
A program a person allowed to use an MCP server is kept with its name, the person's name and groups at that moment, and the digests of its tokens, until the person removes it or its time is over; a program that registered itself is deleted 30 days after nobody uses it any more.
A switch an administrator pulled on MCP is kept with who pulled it and why until it is lifted; an ended session is kept for a day.

## Content in traces is a setting

`telemetry.content` has three values.

| Value | Traces contain |
|---|---|
| `none`, the default | Metadata only |
| `redacted` | Prompts and answers after the removal of secrets, e-mail addresses, phone numbers and the names from the user's own token |
| `full` | Everything |

With `none`, the code that could read content for a trace is never asked for it, which is a stronger position than filtering it out afterwards.
Redaction is a safety net and not a promise: it can't know the names of other people in a prompt, for example.

For requests that a rule puts under `retention: none`, the setting is ignored and nothing is recorded.

The content is on the span of the request twice.
`aigw.content.input` and `aigw.content.output` hold the bodies as the program sent and received them, which is what you want when you ask what a request really carried.
`gen_ai.input.messages`, `gen_ai.output.messages` and `gen_ai.system_instructions` hold the same conversation in the structure of the [OpenTelemetry conventions for generative AI](https://github.com/open-telemetry/semantic-conventions-genai), whatever format the program spoke, so that a backend which knows the conventions can show it as a conversation.
Files are named by their kind without their bytes, and reasoning is there only where the provider gave readable text: what is sealed for one provider is nothing anyone can read.

Each attribute holds at most 64 KiB and stays valid JSON.
A program sends the whole conversation with every request, so a long one doesn't fit.
The oldest messages go first then, and one message with the text `[CUT]` stands in their place, because the last turns are what an investigation needs.
An answer and the instructions keep their beginning and end in `[CUT]`.
[The reference](../reference/metrics-and-settings.md#content-on-the-span-of-a-request) lists the attributes.

## Stored content is a setting

The gateway can keep what requests carried in its own database.
It doesn't unless somebody sets `store.content`, and it exists for two jobs: showing a gateway to people who haven't seen one, and finding out what a request that went wrong really sent.

| Value | Postgres holds, for each request |
|---|---|
| `none`, the default | Nothing |
| `redacted` | The three bodies below after the removal of secrets, e-mail addresses, phone numbers and the names from the user's own token |
| `full` | The three bodies as they were |

The three bodies are the request as the program sent it, the request as the provider got it after translation, and the answer as the program received it; a stream is put together into its final message with its tool calls.
The request's headers are kept without any whose name contains `auth`, `cookie`, `key`, `token`, `secret`, `session`, `signature`, `password` or `credential`.
The headers a proxy adds on the way are left out as well, such as `X-Forwarded-For`, `Forwarded`, `X-Real-Ip` and `Via`: they hold the address a person sat at, which says nothing about the request.

A body longer than `store.maxContentBytes`, 256 KiB by default, is cut and says so.
The cut is made inside its texts: the first ones are kept until the limit is used up, the one that crosses it ends with `[CUT]`, and each later one is only `[CUT]`.
The fields, their order and the numbers stay, so a cut body is still JSON that a program can read.
Two cases end early instead and are JSON no more: a body that was none to begin with, and one whose fields alone take more than twice the limit and a kilobyte.

With `none`, the running gateway has nothing that copies a body, and nothing is ever asked for one.

Be plain with your users about what the other two values mean.
Every prompt and every answer of every person sits in a database that your operators run, for `store.keepContent`, which is 72 hours by default; a worker deletes it after that, also once the setting is back at `none`.
A provider that keeps nothing doesn't change this: zero data retention is a promise about the provider's store, and this is yours.
`redacted` lowers the risk and doesn't remove it, for the reasons in the section above.

Six things limit the damage.

- A request that a rule puts under `retention: none` is never stored, whatever the setting says. Neither is a call that only counts tokens.
- Reading needs two memberships: an admin group and one of the groups in `auth.contentReaders`. Nobody can read while that list is empty, and `full` without it is refused when the gateway starts. The owner of a request can't read its stored content through the gateway either; they have it already.
- Every read is written to the audit log as `content.read`, with the reader and the request ID, in the same transaction as the read. A read that can't be logged returns nothing.
- The bodies and the headers are sealed with the gateway's [sealing keys](../reference/configuration.md) before they leave the replica, with XChaCha20-Poly1305. Redis, Postgres and every backup of them hold the request ID, the user, the time and one sealed text. The worker that copies content has no key and needs none. The admin API opens content for a reader and for nobody else, so the `admin` role needs the same `sealing.keys` as the replicas while content is kept. Without keys the configuration is refused, and a replica that can't seal keeps nothing. Somebody who can read the database and not the keys learns who sent a request when, and how long its content is.
- Where nothing is kept of a request, its event says why in `contentNotKept`: `policy` for a rule of zero data retention, `expired` once `store.keepContent` has passed, `pending` for the first two minutes, in which a worker may still be storing it. The field is missing when the gateway can't tell, which is the case for requests from a time the setting was off and for content that was lost on its way.
- `/api/v1/me` tells everybody who signs in that content is kept, for how long and by how many people it can be read, and the web UI shows that as a notice. The list of events says only whether content exists for a request; it never carries a body.

Content travels from the replicas to a worker through Redis, which keeps the last thousand requests' worth and drops the oldest beyond that.
So a worker that is away for long loses content instead of filling the store every request depends on, and Redis needs room for it: up to a thousand times three bodies of `store.maxContentBytes` in the worst case.
Content that can't be handed over is lost, and the request it belonged to is unaffected.

Work out the room before you set `full`, because stored content is large next to everything else the gateway keeps.
A usage event is a kilobyte or so. The content of one request is the whole conversation, a second copy of it where the gateway changed or translated it for the provider, and the answer, all sealed and written as base64, which adds a third.
In a load test with request bodies of 100 KiB, each request left about 140 KB in the store.
With bodies of 400 KiB at 150 requests a second, about 50 MB a second went into Valkey's log and into Postgres, and the test filled a disk of 47 GB.
A coding agent sends its whole conversation with every turn, so bodies of that size are ordinary late in a session.

Multiply your own numbers: requests a day, times what one request leaves, times the days of `store.keepContent`.
At 140 KB a request, 100,000 requests a day and 72 hours, that is about 42 GB in Postgres before indexes and before the space deleted rows hold until a vacuum returns it.
Three settings bring it down: a smaller `store.maxContentBytes`, which is the cap on the texts of each body, a shorter `store.keepContent`, and `redacted` or `none` for everybody but the trial you need it for.
If Valkey writes its log to a disk, give that disk the same thought, and set an alert on both disks before the first day.

The copy is the only part a client waits for: about 20 microseconds for a short request and 60 for a conversation of 400 kB, measured by `BenchmarkStoredContent` on a laptop.
Everything else happens after the handler has returned and the client has its whole answer: putting a stream together, cutting or redacting, sealing and the call to Redis.
That part takes a replica about 0.4 ms of one core for a short request and 3 ms for the long one with `full`, and 1 ms and 17 ms with `redacted`, whose search for secrets and names is the slow step.
Sealing alone is about 15 microseconds for 4 KiB and under a millisecond for 256 KiB.
At most 64 requests' content is on its way in one replica at a time; beyond that it is dropped with a line in the log, so a slow Redis costs content and no memory.
A replica that stops waits for what is on its way.

A sealing key has to stay in `sealing.keys` until the content it sealed has ended, which is `store.keepContent` after it was last the active one.

Database backups hold what the database held.
If yours are kept for longer than `store.keepContent`, so is the content in them.

## Zero data retention

Some models are served under terms that let the provider keep prompts for weeks unless the account has an exception.
Nothing in an answer reveals which case applied, so the gateway has to rule the bad case out before it sends the prompt.

A rule of the [models policy](../reference/policies/gateway-model.md) with `retention: none`, on a route or in a `require`, allows only upstreams that prove they store nothing.
The proof comes from the provider's own API, and a worker fetches it for each upstream once a minute:

| Upstream | What counts as proof |
|---|---|
| Bedrock | The account's retention mode is `none` for the region and the endpoint, and Bedrock's own invocation logging is off |
| Anthropic | The workspace API reports that nothing is stored. This needs `workspace` on the upstream |
| Foundry | Azure reports content logging as off for the resource, and every deployment in it is one of OpenAI's models. Nothing can be asked about Claude on Foundry, so a resource that holds a Claude deployment never qualifies |
| Vercel | Nothing is asked. The gateway demands zero data retention in every request that needs it, and Vercel refuses if no provider behind it qualifies. Model families that every provider behind Vercel retains are refused by the gateway itself |

The rules that follow from "no proof means no":

- If a provider reports another mode, its upstream is out at once. If the provider can't be asked, the last proof stays good for 10 minutes. A long outage of the workers therefore stops these models, which is the safe direction.
- Every call passes the same gate: retries, failover, summaries at compaction and web search continuations. The code that calls a provider takes the retention decision as an argument and can't be called without one.
- The rule follows the model that answers. A name that stands for it doesn't get around it, and neither does a second model that a request names as an advisor or a fallback.
- Nothing is substituted. If no upstream qualifies, the client gets a 403 that says the prompt was not sent, and the gateway never picks another model by itself.
- Request fields and tool types that the gateway doesn't know to work without storage are refused, because a new server-side tool may store what it sees. Once you have checked one with the provider, name it under `allow` of a `require` rule.
- `store` is `false` in every request to OpenAI's formats, and stored responses are refused, for all models.

Each usage event records the retention level of the upstream that served it and how that was proven.
With the provider's request ID in the same event, you can show for any single call under which terms it ran.

One gap remains.
Between two checks, someone with admin rights at a provider could switch storage on, and calls would be stored until the next check: a minute as a rule, ten at most.
On AWS a second lock closes it, since an account in mode `none` rejects the call itself and an organization policy can forbid changing the mode.
`deploy/terraform/aws/organization` sets that policy up.

`retention: efs` exists as a level for providers that store encrypted data in a bucket you own.
No upstream can prove it yet, so a rule with `efs` refuses every request it matches.

## Residency

A `require` rule with `residency: "eu"` allows only upstreams marked `residency: eu`, for every call of the people or models it applies to.
The mark is your statement about the upstream.
`aigw config validate --online` checks it against the provider where it can: for a Bedrock inference profile it reads the regions the profile can route to, since the prefix of a profile ID is not a promise.

## What a shadow run sees

A candidate version in a [shadow run](../guides/deploy/rollout.md) receives copies of real requests, prompts included, because it has to make the same decisions.
The prompts are in its memory while it works, as in the live version.
The comparison it stores consists of metadata and hashes.
A copy is accepted only from the gateway's own identity, and the candidate gets a store without write methods, so it can't charge anyone.

## What the gateway can't promise

A [policy](policies.md) steers honest users.
Client names and versions come from headers that anyone can set, so a rule about them is a guardrail and no security boundary; model access, budgets and the requirements about data depend on [the signed token](sign-in.md) alone.

Secret detection searches for known shapes of keys.
It finds an AWS key and misses a password in a sentence.
