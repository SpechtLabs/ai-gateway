<!--
The pull request title becomes the commit on main and feeds release-please, so
it must follow Conventional Commits, for example:
  feat(bedrock): support the mantle endpoint
  fix(failover): keep the session on its new upstream
-->

## What and why

<!-- What does this change, and what problem does it solve? Link the issue if there is one. -->

## How to verify

<!-- The commands a reviewer can run, and what they should see. -->

## Checklist

- [ ] `mise run check` passes
- [ ] `mise run e2e` passes, if the change touches the request path, the worker or the state
- [ ] A change on the request path comes with a benchmark
- [ ] The previous release can still read what this one writes to Redis, Postgres, events and sealed content
- [ ] Documentation under `docs/` is updated
