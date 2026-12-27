---
title: The database
icon: mdi:database
---

Postgres keeps what has to outlive a restart of Redis: who used what, what it cost, and who changed which setting.
No inference request waits for it, and the `serve` role has no login; [The parts and what each one does](architecture.md) explains that split.
This page explains how the tables are laid out so that they stay fast and cheap to run when they hold hundreds of millions of rows, and how they change from one version to the next.
[Run database migrations](../guides/deploy/database-migrations.md) is the runbook.

The gateway needs Postgres 17 or newer.
The tests run against 17 and 18 with every change, so that a migration which only the newer one understands doesn't get in.

There is no ORM.
The queries are SQL in `pkg/store/postgres`, sent with `pgx`, and the tables are SQL files in `pkg/store/postgres/migrations`.
With an ORM, the queries that matter here (partition pruning, upserts into totals, keyset pages) would be raw SQL anyway.

## One request, one row

`usage_events` has a row for every request: who, which model, which provider, tokens, cost, status, timings.
Its column `decision` holds [why the request went where it went](request-path.md#why-a-request-went-where-it-went) as one JSON document, read only when someone opens that request.
It has no prompt and no answer, and [What is logged and what never is](data.md) says what else each store holds.
The tags a client sent with a request are in `tags`, an array of at most eight short strings.
It is by far the largest table, so three decisions are about it.

The table is partitioned by day.
A dashboard for last week reads seven partitions and never touches the rest, and removing a day that is older than `store.keepEvents` drops one table.
That takes milliseconds and frees the disk at once.
Deleting the same rows one by one would write them all again as dead rows first, and leave a table that only `VACUUM FULL` shrinks.

The ID of a request is a UUID of version 7, which starts with the time in milliseconds.
New IDs therefore land next to each other in the index instead of all over it, which keeps the part of the index that is in memory small.
The time in the ID also names the partition: a search for one request reads one index of one day.

Every event gets a `cursor`, a number that only grows, in the transaction that stores it.
The usage API hands out events in that order, so a program that exports them page by page can stop and go on at any point without missing one.

## Totals for the dashboards

No dashboard reads the events.
The worker adds each event to three tables of totals in the same transaction that stores it, so the totals and the events can't disagree.

| Table | One row per | Answers |
|---|---|---|
| `usage_hourly` | person, hour, client, model and provider | A person's own charts, and anything by hour |
| `usage_daily` | the same per day in UTC | Spending by person, group or day over weeks and months |
| `usage_hourly_models` | hour, client, model and provider, of everyone | Organization-wide charts and the health of providers |

The provider page has small tables of its own. The first three are written in the same transaction as the events:

| Table | One row per | Answers |
|---|---|---|
| `health_minutes` | minute and provider | Requests that ended there and whose failure the failed ones were, calls and failed calls by kind, and the wait for the first byte |
| `failovers_hourly` | hour, model, the provider that failed, the one that answered, and the kind of failure | Which requests needed a second provider, and the time that cost |
| `breaks` | time a model was taken out at a provider | The history of the circuit breaker. `until` is the end of the pause, `closed_at` the moment a request was answered there again |
| `refusal_minutes` | minute, side, error code and replica | Requests the gateway refused before they started, which have no event |

A percentile can't be added up, so `health_minutes` counts the waits in 34 slots with fixed bounds, and the percentile of any span is read from the sum of its slots.
The replicas have no login at Postgres: a break goes into a Redis stream in the same script that takes the model out, and the worker copies it within seconds.
A refused request never becomes an event, so each replica counts its refusals in memory and writes its totals per minute to Redis every five seconds, which costs a refusal no Redis command.
The worker copies them with the higher number winning, so copying a minute twice changes nothing; a replica that is killed loses the count of its last five seconds.
All four tables are about the same span as the events and leave with them after `store.keepEvents`.

A question is answered from the smallest table that keeps apart what it asks about.
The totals also count the failures a provider caused and the requests that needed a second provider, which is what the provider health views show.
They stay when the events are gone, so a chart of last year works with 90 days of events.

## How fast it is

`mise run db:scale:load` fills a Postgres 18 with 49 million events of 90 days from 5,000 people, and `mise run db:scale` asks what the web UI asks.
The numbers are from a laptop, with the answer already in memory.

| Question | Time |
|---|---|
| My own 30 days by day and model | 2 ms |
| Everyone's 90 days by day and model | 94 ms |
| Everyone's 90 days by person | 940 ms |
| 30 days by group | 760 ms |
| One group's 30 days by day | 650 ms |
| Providers, 7 days by hour | 15 ms |
| My newest requests | 5 ms |
| One request by its ID | 0.3 ms |
| The newest failures of one provider | 18 ms |
| The most expensive sessions of 30 days | 115 ms |
| A filter that matches nothing in 7 days | 1.5 s |

The last row is the worst case of the search: a filter no index serves, which reads every event of the chosen days.
It grows with the days chosen and not with the size of the database.

The events take 630 bytes each with their indexes, so 100 million requests are about 63 GB.
The test fails when an answer takes more than two seconds.

## IDs

Everything the gateway names gets a UUID of version 7 from `pkg/id`: requests, grants, shadow runs, entries of the audit log.
People keep the ID their identity provider gave them, as `issuer:subject`.

## Users and groups from the identity provider

Three small tables hold what an identity provider sent by SCIM: `directory_users`, `directory_groups` and `directory_members`.
Each user and group keeps the resource as it was sent, in a `jsonb` column, because SCIM clients read back what they wrote, and next to it the few columns the gateway works with: the names, the external ID and the active flag.
A deleted user stays as a row with `deleted_at`, so that history keeps a name and a token that is still valid doesn't bring the person back.

No request reads these tables.
The `admin` role turns them into one document and publishes it to Redis, as [Users and groups](users-and-groups.md#how-a-change-arrives) describes, and the `serve` role still has no login.
For 5,000 users in 300 groups, reading and encoding that document takes about 130 ms on a laptop.

## Changing the tables

A change is a numbered SQL file.
`aigw migrate` applies the files a database lacks, each in its own transaction, and notes its checksum, its duration and the version of the program in `schema_migrations`.
This is about 800 lines of Go in `pkg/store/postgres/schema` instead of a migration library, because the part that matters at this size is one no library has: indexes on partitioned tables.

Postgres can't build an index on a partitioned table without blocking writes to it.
A migration therefore only declares the index, which is instant, and `aigw migrate` then builds it on one partition after the other with `CREATE INDEX CONCURRENTLY`, newest first.
Requests go on, the command can be interrupted, and `aigw migrate status` shows how far it is.

Four rules keep a migration from stopping a running gateway:

- A statement gets five seconds to lock a table. If a long query is in the way, the migration gives up and tries again, instead of making every request queue behind it.
- A change keeps the previous version of the gateway working, so the migration runs first and the rollout follows. Going back to the old version needs no change to the database.
- A file that was released never changes. A database refuses a binary whose copy of a file it ran differs.
- `squawk` reads each new file in CI and names statements that rewrite or lock a table.

Two files in the repository show what a migration did, and a review sees both: `testdata/layout.golden` lists every table, column and index, and `testdata/migrations.lock` every checksum.
[The migrations' own page](https://github.com/SpechtLabs/ai-gateway/blob/main/pkg/store/postgres/migrations/README.md) says how to write one.

## What the worker keeps up

Once an hour the worker creates the partitions of the next days and months, drops the days of events that are past `store.keepEvents`, and removes the sessions, the minutes of provider health and of refusals, the failovers and the breaks of the same age.
A second worker that does the same at the same moment finds the work done.
