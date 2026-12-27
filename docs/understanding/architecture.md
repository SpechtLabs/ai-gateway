---
title: The parts and what each one does
icon: mdi:sitemap-outline
---

A gateway does two jobs that don't fit together well.
One is answering inference requests, which is urgent, runs for minutes per stream and must never wait.
The other is everything around it: storing usage, serving dashboards, fetching prices, taking users from the identity provider.
If both live in one process with one database, a heavy usage query can slow a prompt, and an outage of the database stops every coding agent.

ai-gateway is one binary, `aigw`, and one container image, run in separate roles.
Each role scales and fails on its own, and the role that serves prompts depends on as little as possible.
This page says what each part holds, why the split is where it is, and what keeps working when a part is away.

```mermaid
flowchart LR
  C[Coding agents, scripts, pipelines] --> LB[Load balancer]
  B[Browser, usage API clients] --> LB
  E[Identity provider] -- "users and groups, by SCIM" --> LB
  LB -- "inference, MCP" --> S[serve, 3 or more]
  LB -- "/ui, /api, /auth, /scim" --> A[admin]
  S --> P[Model providers]
  S --> M[MCP servers]
  S <--> R[(Valkey)]
  R -- "usage events" --> W[worker, 2 or more]
  W --> PG[(Postgres)]
  W -- "prices, proofs, limits, policies" --> R
  W -. "what do you store?" .-> P
  A --> PG
  A -- "directory, blocks, grants" --> R
```

The diagram shows a deployment with three services.
`aigw migrate` is missing from it because it runs once before a new version starts, brings the database schema up to date, and ends.

## The role that serves requests

`serve` answers inference requests and the MCP protocol, and does nothing else.
It verifies the token, evaluates the policies, picks the upstream, translates where needed, streams the answer and reports what it cost.
[How a request travels](request-path.md) follows those steps.

What a replica holds is in memory and can be lost: the signing keys of the identity providers, the compiled policies, short-lived credentials for the providers, and the documents the other roles publish.
What a session needs is in Valkey or sealed inside what the client sends back, so any replica can serve the next turn of any conversation, and a new replica is useful as soon as it has loaded one snapshot and fetched its provider tokens.
It never waits for Postgres or for a provider's model list to start.

`serve` has no login for Postgres at all.
A slow usage query therefore can't slow a prompt, whatever the dashboards ask for.
The repository holds the line in the code as well, with a lint rule that forbids the packages of the request path to import the package of the database.

It scales on open streams, with CPU as a second signal.
Requests per second says little here, because one request can last minutes.
For the same reason the load balancer in front has to spread HTTP/2 requests and not connections, or old replicas keep all the traffic after scaling out.

## The role for people and the identity provider

`admin` serves the web UI, the usage API and everything that needs a browser or the database: blocking a user, a temporary grant for a budget, the pages where a person connects their account to an MCP server.
It is also where the identity provider delivers users and groups by SCIM.

`admin` uses Postgres and Valkey.
A change that has to reach the request path, such as a blocked user or a new group membership, is written to Postgres with an entry in the audit log and published to Valkey, where the replicas of `serve` pick it up within seconds.
[Users and groups](users-and-groups.md#how-a-change-arrives) describes that path for the directory.

When stored content is on, `admin` is the one role that opens it for a reader, so it needs the same sealing keys as `serve`.
[What is logged and what never is](data.md#stored-content-is-a-setting) explains who can read what.

## The role that works in the background

`worker` does what can wait.

- It copies usage events from Valkey to Postgres in batches, and adds each one to the totals in the same transaction.
- It asks each provider what it stores, once a minute, and publishes the proofs of zero data retention.
- It looks for new versions of the policies and the limits file every minute, validates them, and hands them to the replicas.
- It refreshes prices every hour.
- It settles the requests of a `serve` replica that died, with an estimate.
- It keeps the database tidy: new partitions, old days dropped.
- It fills Valkey again from Postgres when Valkey comes back empty.

Two or more workers run at once and all are active.
They share the stream of events, so more workers mean more throughput with no leader to elect, and a job that must not run twice takes a lock in Valkey that expires after 15 seconds.

The worker moves sealed things without being able to open them.
Stored content and people's tokens for MCP servers pass through it on their way to Postgres, and it holds no key for either.

## Why Valkey sits between them

Everything that several replicas have to agree on at once lives in Valkey, or in Redis, which speaks the same protocol: what a person spent in each window, which requests are in flight, the upstream a session runs at, how full a quota is.
A request touches it twice.
One script before the call checks the block, the budgets and the concurrency, picks the upstream and reserves its quota; a second script after the last byte charges the cost, frees the slot and appends the usage event.
Because each is one script, two replicas can't both take the last free slot or the last free tokens.

Valkey is also the message path between the roles, in both directions.
Usage events wait in a stream until a worker has stored them, and prices, proofs, limits, policies and the directory travel the other way as documents that each replica loads.
The design record weighed a message broker for the events and decided against one: at a few hundred events per second, Kafka or Redpanda adds a system to run without solving a problem the gateway has.

It runs without cluster mode, because the scripts touch a person's keys and the event stream together.
It runs with `noeviction` and is sized for 24 hours of events, because an event that no worker has stored yet is never trimmed.

## Why Postgres is behind the worker

Postgres keeps what has to outlive a restart of Valkey: usage events and their totals, users and groups from the identity provider, grants, blocks, prices, the audit log, and the last valid version of the policies and the limits file.
[The database](database.md) explains the layout.

Only `admin`, `worker` and `migrate` reach it.
That puts a queue between inference and the database: when Postgres is slow or down, events wait in Valkey and prompts go on.
The copy of the last valid policies and limits is there for the opposite case, so that a new instance can start when the bucket they come from is missing or broken.

## The identity provider and the model providers

The gateway doesn't keep passwords, keys or a list of users that somebody fills in.
The identity provider issues the tokens people and pipelines sign in with, and can push users and groups to `admin`.
A replica checks a token against signing keys it holds in memory, so no request waits for the identity provider; [Sign-in without API keys](sign-in.md) has the details.

The model providers are called by `serve` and asked about retention by `worker`.
Everything else the gateway knows about them was looked up before the deployment: `aigw config resolve` asks the providers once and writes the exact model strings, price sources and context windows to a lock file that is reviewed with the configuration.
The running gateway never discovers a model, so a new deployment at a provider can't change where traffic goes.
Only price values are refreshed while it runs.

## One address in front

People are given one address.
A load balancer sends the web UI, its API, the sign-in and SCIM to `admin`, and everything else to `serve`.
The local stack does this with Caddy in front of three `serve` replicas, two workers and one `admin`, and [Run it on your laptop](../getting-started/quickstart.md) starts it.

## One process for a small installation

`aigw all` runs `serve`, `worker` and `admin` in one process on one address, for a trial or a small team.
It trades the separation above for one service to run: the three stop, start and scale together, and it is the only place where the code of `serve` shares a process with a Postgres login.
[Run a trial beside your gateway](../guides/deploy/trial.md) builds on it.

## What keeps working when a part is away

| What fails | What happens |
|---|---|
| A `serve` replica crashes | Its open streams break and the clients retry on another replica. A stream can't move to another replica. A worker settles its requests after about 10 seconds, with an estimate |
| A `serve` replica shuts down | It reports not ready, takes no new requests, and finishes its streams for up to `server.drainTimeout` |
| A worker crashes | Another worker takes over its events after about 10 seconds |
| All workers are down | Inference goes on and events wait in Valkey. Proofs of zero data retention expire after 10 minutes, which stops the models that need one |
| `admin` is down | Inference goes on. The web UI, the usage API and SCIM don't answer |
| Postgres is down | Inference goes on, events wait in Valkey, and the web UI shows no usage |
| Valkey is down | Requests go on for 5 minutes with the last numbers each replica saw, then stop. See [budgets](budgets.md#when-redis-is-away) |
| A provider fails | The request moves to the next upstream before the first byte. See [failover](failover.md) |

A dead replica is found by a lease.
Each replica renews a key in Valkey every 3 seconds, and the key expires after 10.
The start script lists every request under its replica, so when a replica's key is gone, a worker settles its requests with an estimate and frees their slots.
If the replica was only cut off and reports the real cost later, the charge is corrected.

The five minutes without Valkey are a decision and not a limit of the code.
For that time a replica decides from the last numbers it saw, keeps finished requests in memory and in its log, and settles them when Valkey returns.
After that it refuses, because a gateway that can't count is a gateway without budgets.
A Valkey that comes back empty is treated as still away until a worker has restored the spend of the current windows, the grants and the blocks from Postgres.

The direction is the same in every row: when the gateway can't know whether a rule holds, it refuses.
[Design goals](design-goals.md#when-in-doubt-refuse) names the few exceptions.
[Respond to an alert or an outage](../guides/operate/respond.md) is the guide for the day one of these rows happens.
