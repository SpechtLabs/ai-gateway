---
title: Operate the gateway
order: 30
icon: mdi:heart-pulse
---

This guide helps when an alert fires, and lists the work that comes back regularly.
[Metrics and settings](../reference/metrics-and-settings.md) explains every metric.
[When something fails](../plan.md#when-something-fails), in the design decisions, explains why the gateway reacts the way it does.
If one person reports one failed request, start with [Troubleshooting](troubleshooting.md), which is ordered by the status and the message they saw.

The gateway is tested with Redis from 7.2 or Valkey from 8, and with Postgres from 17.
`mise run test:minimum` runs the tests of the shared state and the database against exactly those.

## React to an alert

Terraform creates these alerts in Cloud Monitoring.
Start with the metric, and then read the logs of the role it belongs to.

| Alert | Users notice | Do this |
|---|---|---|
| Usage events wait for more than 5 minutes | Nothing at first. After 10 minutes without a worker, models that need zero data retention stop | Check that the workers run and Postgres answers. Valkey is sized to keep 24 hours of events, which is [9 GB at 100 requests per second](../understanding/budgets.md#what-redis-keeps-for-a-request). [Handle an outage](#handle-an-outage) has the hours for other loads |
| No worker reports | The same | Check that the workers run |
| An upstream lost its proof of zero data retention | These models answer with 403 if no other upstream qualifies | Find out who changed the provider's setting, then restore it. The gateway notices within a minute |
| A policy fails to evaluate | Requests are refused | Upload the last good policy file again |
| The file with user limits or policies is invalid | Nothing, the previous version stays active. For policies that is the whole tree, also when only one kind doesn't compile | The label `document` says which one. Fix what the log of the worker names, and upload the file |
| Total spend passed its warning or alert level | Nothing | Compare the spend by user and by model. Many users and a wrong price look the same in the total |
| Requests are decided without Valkey | Nothing for 5 minutes, then every request is refused | Restore Valkey within those 5 minutes. [When Redis is away](../understanding/budgets.md#when-redis-is-away) describes what the replicas do meanwhile |
| Somebody else read a secret | Nothing | The audit log of Secret Manager names who read it. If you don't know them, replace the secret at its provider |
| More than 5% of requests fail | Errors | Look at `aigw_upstream_errors_total` by `upstream` and `kind` |
| The gateway adds more than 15 ms at p99 | Slower first answers | Check the CPU of `serve` and the latency of Valkey |
| Valkey is more than 70% full | Nothing until it's full, then the gateway stops | If events pile up, fix the workers. Otherwise choose a larger node |
| Postgres uses more than 85% CPU | Nothing, usage appears later | Look for slow queries in Query Insights, or choose a larger machine |

## Open the dashboard

`aigw dashboard get` prints a Grafana dashboard for the metrics, logs and traces of the gateway.
Import it under Dashboards, New, Import, or provision it from a file, and pick the three data sources at the top.
It belongs to the version of `aigw` that printed it, so print it again after an upgrade.

The same file is in the repository as `deploy/dashboards/aigw-gateway.json`.
Its last row needs the logs, which the gateway only sends with `OTEL_LOGS_EXPORTER=otlp`.
[Watch the gateway](observe.md) describes each row and the queries that lead from a panel to one request.

## Find one request

Every answer has the header `X-Aigw-Request-Id`.
The log contains one line for the request under this ID, with the user, the model, the upstream and the status, and the ID of its trace.
Prompts and answers are in neither, so ask the user what they sent.

## Tell whose failure it was

Open **Providers** in the web UI, or ask the API:

```bash
curl -s -H "Authorization: Bearer $TOKEN" "$AIGW/api/v1/health?from=2026-12-16T00:00:00Z" | jq '.breaks, .failovers'
```

`failed.provider` of a provider says how many requests it lost, `failed.gateway` how many were the gateway's own doing.
A provider with many `failedAttempts` and as many `rescued` had a bad hour that nobody noticed, because the next upstream answered.
`breaks` lists when the gateway stopped sending a model there, for how long, and the last thing the provider said.

To see who the failures behind a number hit, filter the usage. The same filter works in the search of the web UI, which lists the single requests with their calls:

```bash
aigw usage get 'side == "provider" && "bedrock" in tried' --everyone --since 2h --by model,user
```

[Whose failure it was](../reference/api.md#whose-failure-it-was) lists what counts on which side.
If `failed.gateway` is above zero, look for `upstream_auth` first: a provider refused the gateway's own login.

## Handle an outage

**Valkey is down.**
The gateway continues for 5 minutes with the last numbers it saw, and then refuses requests.
When Valkey comes back empty, the workers restore this window's spend from Postgres first.
Don't create the missing keys by hand: the marker that says the state is complete has to come last.
[How budgets are counted](../understanding/budgets.md#when-redis-is-away) describes what the replicas do in those 5 minutes.

**Redis drops keys.**
The workers log `Redis runs with maxmemory-policy ...` every 6 hours, and `aigw_redis_evicts` is 1.
Nothing is lost yet: Redis only drops keys when it is full.
When it is, the first to go are the keys with an end date, which are people's open requests and this window's spend, and then the events that wait.
Set `maxmemory-policy` to `noeviction` on the instance; on Memorystore for Redis that is `gcloud redis instances update NAME --region REGION --update-redis-config maxmemory-policy=noeviction`.
The metric goes back to 0 within seconds.

**Postgres is down.**
Inference continues, and the web UI shows no usage.
Events wait in Valkey, and the workers catch up by themselves.
Waiting events are the only thing that fills Valkey, by about 1 KB for each request.
The default node, `HIGHMEM_MEDIUM`, takes 10.4 GB of keys, which is this long:

| Requests per second, around the clock | The 70% alert fires after | Valkey is full after |
|---|---|---|
| 50 | 39 hours | 55 hours |
| 100 | 19 hours | 27 hours |
| 115 | 17 hours | 24 hours |
| 200 | 10 hours | 14 hours |

The alert on waiting events fires first, after 5 minutes, and the one on memory is the last warning before the gateway stops.

The table is arithmetic on a measured event size, and it rests on two assumptions about Memorystore. Check both when you set the alert:

- that the alert's metric, `memory/maximum_utilization`, counts against the 10.4 GB that take keys and not against the node's 13 GB. If it counts against the node, the alert fires later than the table says, at about 88% of the space for keys,
- that a full node refuses writes, which is what `maxmemory-policy: noeviction` asks for, and that the gateway then treats Valkey as away: 5 minutes on its own numbers, then refusals.

The 10.4 GB itself is from Google's table of node sizes.

Above 115 requests per second the node doesn't hold a full day: set `valkey.node_type` to `STANDARD_LARGE`, which takes twice as much.
[What Redis keeps for a request](../understanding/budgets.md#what-redis-keeps-for-a-request) has the measurement behind the table.

**A provider is down.**
Sessions move to the next upstream of their route.
`aigw_failovers_total` shows from where, to where and why.
A route with one upstream has nowhere to go, so add a second one if that hurts.
[How failover keeps a session alive](../understanding/failover.md#what-moves-and-what-is-lost) says what a moved session loses.

**A user's token leaked.**
Block the user in the admin page, which works at once.
Then revoke their sessions at the identity provider.
The token itself stays valid there until it expires.

## Change the limit of a user

Change the file with user limits for a lasting change, and upload it:

```bash
gcloud storage cp limits.csv gs://example-project-aigw-limits/limits.csv
```

It applies within a minute, and money already spent in the window still counts.
For a single exception, grant extra dollars in the admin page instead.
They end with the window.

## Replace the sealing key

Encrypted reasoning travels through the clients, sealed with this key.
A replica that lacks the key can't read a session that another replica sealed, so a new key goes out in two rollouts:

1. Add `sealing-key-2` to `secrets` in `terraform.tfvars`, apply, and [store a value](deploy-google-cloud.md#store-the-secrets).
1. Add the key to `sealing.keys` in the config, leave `active` as it is, and roll out.
1. Set `active` to the new key and roll out again.
1. Remove the old key after 90 days.

Sessions that were compacted with a removed key lose their earlier conversation.

## Test a restore

Do this before the first users arrive, and then twice a year.

1. Restore the latest backup of Cloud SQL into a new instance.
1. Run `aigw migrate` against it, which has to find nothing to do.
1. Compare the spend of the last week with the live database.
1. Delete the instance.

Valkey needs no restore.
Its data lives for days, and the workers rebuild the spend from Postgres.

## Measure the added time

The load test sends the same requests through the gateway and straight to the mock provider, and compares the time to the first event:

```bash
mise run dev:up
mise run loadtest
```

By default it starts 150 requests per second with bodies of 400 KiB, which keeps about 1,900 streams open.
Before the first request it says how many requests it sends, how much stored content they write at most, and how much room the Docker disk has.

It refuses to start in three cases:

- The running stack has a key of a real provider, which `deploy/local/providers.sh --mock-only` finds out. No flag gets past this.
- The gateway stores content (`store.content`), unless you pass `-keep-content`. At the defaults that is up to 6.9 GiB: 9,000 requests of 400 KiB, kept as sent and as forwarded.
- The Docker disk would be left with less than `-min-free`, which is 10 GiB unless you say otherwise.

It looks at the disk every five seconds while it runs, and stops early below `-min-free`.
Run it from the root of the repository, as `mise run loadtest` does.

It fails when the gateway adds more than 5 ms at p50 or 15 ms at p99, or when the machine is too busy to tell.
In that case lower `-rate` or `-stream`:

```bash
go run ./deploy/loadtest -rate 100 -stream 5s
```
