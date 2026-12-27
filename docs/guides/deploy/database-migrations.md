---
title: Run database migrations
icon: mdi:database-arrow-up
---

A new version of the gateway can need new tables, columns or indexes.
`aigw migrate` makes those changes, and this guide says how to run it, how to watch it, and what to do when it stops.
[The database](../../understanding/database.md) explains the tables themselves.

You need the image of the new version, the configuration, and a login at Postgres that owns the tables or is a member of `store.postgres.owner`.

## Choose who runs it

The setting `store.postgres.migrate` has two values.

| Value | Who changes the tables | Use it when |
|---|---|---|
| `job`, the default | Only `aigw migrate`, which you run before a rollout | The deployment has more than a handful of replicas, or the database is large |
| `auto` | The `admin` and `worker` roles, when they start | The deployment is small and a restart of a few seconds more doesn't matter |

With `job`, a replica that finds tables older than it needs refuses to start and says so.
A replica that finds newer tables starts, because that is the old version during a rollout.

With `auto`, any number of replicas may start at once.
One of them changes the tables, and the others wait for it.
A replica that waits isn't ready, so on a database where an index takes an hour to build, `auto` holds up the rollout for that hour.
That is the reason for the job.

## Run the job

Run it with the image of the new version, before any replica of that version starts.

On Cloud Run, Terraform creates the job `aigw-migrate`, and `deploy/cloudrun/rollout.sh migrate` runs it.
By hand:

```bash
gcloud run jobs update aigw-migrate --region "$REGION" --image "$IMAGE"
gcloud run jobs execute aigw-migrate --region "$REGION" --wait
```

The job may run for 24 hours, which the Terraform variable `migrate_timeout` changes.

On Kubernetes, the job is `deploy/kubernetes/base/migrate.yaml`:

```bash
kubectl -n aigw delete job aigw-migrate --ignore-not-found
kubectl apply -f aigw.yaml -l app.kubernetes.io/component=migrate
kubectl -n aigw wait --for=condition=complete --timeout=24h job/aigw-migrate
```

Anywhere else it is one command, which needs the config and a login that owns the tables:

```bash
aigw migrate --config aigw.yaml
```

## See what it would do

`aigw migrate status` lists the migrations the database has and the ones this binary brings:

```console
$ aigw migrate status
applied  0001_baseline.sql  2026-12-20 16:02, took 212ms, by version v1.0.0
pending  0002_add_region.sql

The database has version 1, and this binary needs version 2. Run `aigw migrate`.
```

`aigw migrate --dry-run` prints the same and changes nothing.
With `--output json`, the field `upToDate` says whether this version can start, which a pipeline can test.

The run worked when `aigw migrate status` ends with `The database is up to date.` and lists nothing as `pending`.

## Watch a long run

Most migrations take less than a second, whatever the size of the database, because they only change the description of a table.
An index on the usage events is the exception.
The job builds it on one day of events after the other, newest first, and says which one it is at:

```console
$ aigw migrate status
applied  0002_events_by_model.sql  2026-12-20 16:02, took 38ms, by version v1.1.0
building usage_events_by_model on usage_events, 212 of 400 partitions

The database is up to date. Run `aigw migrate` to finish the indexes.
```

The gateway answers requests the whole time, and the new version may already start.
A search that would use the index is slower until it is there.

## When it stops

Run it again.
A migration runs completely or not at all, and an index that was half built is continued.
The few migrations that change rows in batches are written so that a second run goes on after the last batch.
Neither the Cloud Run job nor the Kubernetes job retries by itself, so that somebody reads the message first.

| Message | Meaning | What to do |
|---|---|---|
| `The migration "<name>" could not get its table.` | A statement waited five seconds for a lock, twenty times | Look for a long query or an open transaction in `pg_stat_activity`, end it, and run the job again |
| `The migration "<name>" of the database is not the "<name>" of this binary.` | The database ran a file whose text differs from the one in this binary. A migration that was released never changes | You run a build that is not a release, or somebody edited the tables' history. Use the released image |
| `The database comes from a development build from before the first release.` | The database was created before migrations were numbered | Start with an empty database |
| `The table that remembers the migrations could not be created.` | The job's login may not create tables | Give the job the login that owns the tables, or a member of `store.postgres.owner` |

A job that was killed in the middle of an index leaves a part of it behind, marked invalid.
The next run removes that part and builds it again.

## Go back to the old version

There is no command that undoes a migration.
You don't need one for a rollback: every migration leaves the tables in a state that the version before it works with, so roll back the replicas and leave the database as it is.
The next release then finds its migration already applied.

If a migration itself was wrong, the fix is a new migration in the next release.

## Before a large migration

The release notes say when a version brings a migration that takes long.
For those:

1. Restore last night's backup into a new instance and run the job against it. That gives you the real duration.
1. Check the free disk space. An index on the usage events needs roughly a tenth of their size.
1. Run the job at a quiet time. It needs no downtime, and it competes with the dashboards for the disk.

## Keep the tables in shape

The worker does this by itself, once an hour.

- It creates the partitions of the next seven days and the next two months, so that the first request after midnight finds its place.
- It drops the partitions of usage events that are older than `store.keepEvents`. Dropping a day takes milliseconds and gives the disk space back at once, which deleting rows never does.
- It keeps the totals, so that the dashboards still show a year that has no single events anymore.

Nothing in this needs `VACUUM FULL`, `pg_repack` or a maintenance window.
