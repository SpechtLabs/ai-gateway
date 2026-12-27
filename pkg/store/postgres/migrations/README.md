# Database migrations

Every change to the tables of the gateway is one SQL file in this directory.
`aigw migrate` applies the files a database lacks, in order, and records each in the table `schema_migrations`.

[The database](../../../../docs/understanding/database.md) explains the tables.
[Run database migrations](../../../../docs/guides/deploy/database-migrations.md) is the runbook for operators.

## Add a migration

1. Create the next file, such as `0002_add_region.sql`. The number has four digits and follows the last one without a gap. The name has lowercase letters, digits and underscores.
1. Start the file with a comment that says what changes and why.
1. Run `mise run lint:sql`, which names statements that would lock a table for long.
1. Run `go test ./pkg/store/postgres/ -run 'TestLayout|TestMigrationsAreLocked' -update` and read the diff of `testdata/layout.golden`. It shows what your file did to the tables.
1. Run `mise run test`.

A file that is on `main` never changes again.
`testdata/migrations.lock` holds the checksum of each file, and a database that ran a file refuses a binary whose copy differs.
Fix a mistake with a new file.

## Rules

There is no way back, on purpose. A migration that went wrong gets a new migration that repairs it, because a "down" script that nobody ever ran is not a plan.

The old version of the gateway keeps running while the migration runs, and for the length of the rollout after it. So each change comes in steps that the old and the new version both work with:

- Add a column with a default or as nullable, and let a later release start to rely on it.
- Stop reading and writing a column in one release, and drop it in the next.
- Rename nothing. Add the new column, write both, move the readers, then drop the old one.

The runner gives each statement five seconds to get its lock, and tries the whole file again up to twenty times when a table stays busy. A statement that needs a long lock on a large table therefore fails instead of stopping requests. Write the change so that it needs none:

- `ALTER TABLE … ADD COLUMN` with a constant default is immediate.
- Add a `CHECK` or a foreign key as `NOT VALID`, and run `VALIDATE CONSTRAINT` as a second statement.
- Change large amounts of rows in batches, in a file with `-- aigw:no-transaction` in its head. The runner then runs the statements one by one, each in its own transaction.

## Indexes on the large tables

`usage_events`, `ingested`, `usage_hourly` and `usage_daily` are partitioned, and Postgres can't build an index on such a table `CONCURRENTLY`.
Write the index for the parent only:

```sql
CREATE INDEX usage_events_by_model ON ONLY usage_events (model, cursor);
```

That takes no time, and the index is not usable yet.
After the last migration, `aigw migrate` builds the index on one partition after the other with `CREATE INDEX CONCURRENTLY`, newest first, and attaches each.
Requests go on in the meantime.
`aigw migrate status` shows how many partitions are done, and a run that was interrupted goes on where it stopped.
Partitions that the worker creates later get the index by themselves.

An index on a table without partitions is built with `CREATE INDEX CONCURRENTLY` in a file with `-- aigw:no-transaction`.
Start the file with `DROP INDEX CONCURRENTLY IF EXISTS`: a build that was interrupted leaves the file unapplied and an index behind that Postgres never uses.

## New tables

- An ID the gateway makes is a `uuid` of version 7, from `pkg/id`.
- A table that grows with time has that time in its primary key, so that it can be partitioned later without being rewritten.
- A table that grows fast is partitioned from the start. Add it to the list in `partitions.go`, and the worker creates and drops its partitions.
- Columns of a fixed width come first.
