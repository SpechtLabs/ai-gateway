---
title: Replace the sealing key and test a restore
icon: mdi:key-change
---

Three jobs come back on a schedule: a new sealing key, a restore test and a measurement of the time the gateway adds.
This guide has the steps of each for a deployment on Google Cloud, as [Deploy on Google Cloud](../deploy/google-cloud.md) sets it up.

You need the Terraform stack of the deployment, the right to roll out, and for the load test a clone of the repository with Docker.

## Replace the sealing key

A replica that lacks a key can't read a session that another replica sealed with it, so a new key goes out in two rollouts.
[Sealing](../../understanding/failover.md#sealing) explains what the key protects.

1. Add `sealing-key-2` to `secrets` in `terraform.tfvars`, apply, and [store a value](../deploy/google-cloud.md#store-the-secrets).
1. Add the key to `sealing.keys` in the config, leave `active` as it is, and roll out.
1. Set `active` to the new key and roll out again.
1. Remove the old key after 90 days.

Sessions that were compacted with a removed key lose their earlier conversation.

To check it, continue a session in Codex or Claude Code that began before the first rollout: it has to go on after the second.
For a new request to a model that reasons, `aigw usage explain <request ID>` lists `The reasoning in the answer was sealed` under `Changes`.

## Test a restore

Do this before the first users arrive, and then twice a year.

1. Restore the latest backup of Cloud SQL into a new instance.
1. Run `aigw migrate` against it, which has to find nothing to do.
1. Compare the spend of the last week with the live database.
1. Delete the instance.

The test passed when `aigw migrate status` against the restored instance says the database is up to date and the two weekly totals are equal.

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
