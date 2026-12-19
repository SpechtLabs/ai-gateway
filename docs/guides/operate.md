---
title: Operate the gateway
order: 30
icon: mdi:heart-pulse
---

This guide helps when an alert fires, and lists the work that comes back regularly.
[Metrics and settings](../reference/metrics-and-settings.md) explains every metric.
[When something fails](../plan.md#when-something-fails) explains why the gateway reacts the way it does.

## React to an alert

Terraform creates these alerts in Cloud Monitoring.
Start with the metric, and then read the logs of the role it belongs to.

| Alert | Users notice | Do this |
|---|---|---|
| Usage events wait for more than 5 minutes | Nothing at first. After 10 minutes without a worker, models that need zero data retention stop | Check that the workers run and Postgres answers. Valkey is sized to keep 24 hours of events |
| No worker reports | The same | Check that the workers run |
| An upstream lost its proof of zero data retention | These models answer with 403 if no other upstream qualifies | Find out who changed the provider's setting, then restore it. The gateway notices within a minute |
| A policy fails to evaluate | Requests are refused | Upload the last good policy file again |
| The file with user limits or policies is invalid | Nothing, the previous version stays active | The label `document` says which one. Fix what the log of the worker names, and upload the file |
| Total spend passed its warning or alert level | Nothing | Compare the spend by user and by model. Many users and a wrong price look the same in the total |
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

## Find one request

Every answer has the header `X-Aigw-Request-Id`.
The log contains one line for the request under this ID, with the user, the model, the upstream and the status, and the ID of its trace.
Prompts and answers are in neither, so ask the user what they sent.

## Handle an outage

**Valkey is down.**
The gateway continues for 5 minutes with the last numbers it saw, and then refuses requests.
When Valkey comes back empty, the workers restore this window's spend from Postgres first.
Don't create the missing keys by hand: the marker that says the state is complete has to come last.

**Postgres is down.**
Inference continues, and the web UI shows no usage.
Events wait in Valkey, and the workers catch up by themselves.
Watch the memory of Valkey.

**A provider is down.**
Sessions move to the next upstream of their route.
`aigw_failovers_total` shows from where, to where and why.
A route with one upstream has nowhere to go, so add a second one if that hurts.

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
It fails when the gateway adds more than 5 ms at p50 or 15 ms at p99, or when the machine is too busy to tell.
In that case lower `-rate` or `-stream`:

```bash
go run ./deploy/loadtest -rate 100 -stream 5s
```
