---
title: Roll out a new version
icon: mdi:source-branch-sync
---

Every change of the image or the config creates a new revision next to the running one.
It first gets copies of real requests, then a growing share of the users, and the old revision stays ready until the end.
`deploy/cloudrun/rollout.sh` does this on Cloud Run.

`deploy/cloudrun/rollout_test.sh` tests the script itself: the order of the steps, the way back when the canary fails or its error rate can't be read, and the refusal of an image without a digest.

You need a deployment from [Deploy on Google Cloud](google-cloud.md), `gcloud` with the right to deploy, `aigw` on your machine, and a clone of the repository for the script.

## Prepare

1. Check a new config and upload it, as in [Deploy on Google Cloud](google-cloud.md#write-the-config).
1. Name the version exactly, the image by digest and the config by generation:

   ```bash
   export PROJECT=example-project REGION=europe-west4
   export IMAGE="europe-west4-docker.pkg.dev/example-project/aigw-ghcr/spechtlabs/ai-gateway@sha256:<digest>"
   export CONFIG="gs://example-project-aigw-config/config.yaml#<generation>"
   ```

1. Let `aigw shadow` reach the admin role, and sign in with `aigw login` or set a token of an admin:

   ```bash
   export AIGW_ADMIN_URL=https://ai-admin.example.com
   export AIGW_TOKEN=<token>   # only in a pipeline
   ```

A version that brings a migration runs it before the new replicas start.
The old version keeps answering while it runs, also while it builds an index on a large table.
[Run database migrations](database-migrations.md) says how to watch it and what to do when it stops.

Policies and the file with user limits don't need a rollout.
The gateway checks for a new version of both every minute, and keeps the old one if a row or a policy is invalid.
[Publish a change to the rules](../policies/publish.md) has the steps for policies.
If the new version brings rules that have to apply together with its configuration, read [When the rules change with a rollout](../policies/publish.md#when-the-rules-change-with-a-rollout) first.

## Roll out

```bash
deploy/cloudrun/rollout.sh all
```

| Step | Does | Stops when |
|---|---|---|
| `migrate` | Changes the database schema in a way the old version can live with | The job fails |
| `deploy` | Replaces the workers, then starts the new `serve` revision without users, under the tag `candidate` | The new revision doesn't report ready |
| `shadow` | Sends copies of 10% of the requests to the candidate for an hour, and compares the decisions | The report contains a difference nobody accepted |
| `canary` | Gives the candidate 1%, 10%, 50% and 100% of the users, 10 minutes each | More than 2% of its answers are 5xx, or the rate can't be read |
| `finish` | Removes the tag and updates `admin` | |

A failed canary goes back to the old revision by itself.
After any other failure the users are still on the old revision, and you can repeat the single step, such as `rollout.sh canary`.

The canary looks at errors only.
Watch the added time, the failovers and the cost per request yourself, at the latest at 50%.

`SHADOW_SAMPLE`, `SHADOW_TIME`, `CANARY_STEPS`, `CANARY_WAIT` and `CANARY_MAX_ERRORS` change the numbers.
A shadow run calls no provider, so it can't check a changed route or model name beyond the decision.
Use more and smaller canary steps for those.

If you expect a difference, such as after a price change, name its type in `SHADOW_ACCEPT=cost`.
In an emergency, `SKIP_SHADOW="<reason>"` leaves the shadow out.
The reason ends up in the log.

## Check that it worked

```bash
gcloud run services describe aigw-serve --project "$PROJECT" --region "$REGION" \
  --format='value(status.traffic)'
```

The new revision has 100% and no revision carries the tag `candidate`.
The panel **Answered** of [the dashboard](../operate/observe.md#get-the-dashboard) stays where it was before the rollout.

## Go back

```bash
gcloud run revisions list --service aigw-serve --project "$PROJECT" --region "$REGION"
OLD_REVISION=aigw-serve-<id> deploy/cloudrun/rollout.sh rollback
```

The old revision brings its old config with it.
Requests that are running finish where they are.

The workers and the database schema stay on the new version.
That's safe as long as every release reads what the one before it wrote, which is why [a changed format takes two releases](../../project/design.md#what-this-requires-from-the-design), a rule of the design.
If the new worker is the problem, run `deploy/cloudrun/rollout.sh deploy` with the old `IMAGE` and `CONFIG`.

## Roll out from GitHub Actions

With `github` set in `terraform.tfvars`, one environment of one repository may deploy, without a stored key.
Add required reviewers to that environment, because whoever can run a job in it can deploy.

```yaml
permissions:
  contents: read
  id-token: write
environment: production
steps:
  - uses: google-github-actions/auth@<commit>
    with:
      workload_identity_provider: "<ci.workload_identity_provider>"
      service_account: "<ci.service_account>"
```

`tofu output ci` prints both values.
The default rollout takes about 1 hour and 40 minutes, so raise `timeout-minutes` if yours is lower.
`aigw shadow` needs a login that the gateway accepts, so add GitHub as an issuer in the config and give the repository an admin group.

## Roll out on Kubernetes

1. Set the image and `AIGW_CONFIG` in your overlay.
1. Delete the last migration job, apply the new one, and wait for it:

   ```bash
   kubectl -n aigw delete job aigw-migrate --ignore-not-found
   kubectl kustomize <overlay> > aigw.yaml
   kubectl apply -f aigw.yaml -l app.kubernetes.io/component=migrate
   kubectl -n aigw wait --for=condition=complete --timeout=24h job/aigw-migrate
   ```

1. Apply the workers and wait, then apply the rest:

   ```bash
   kubectl apply -f aigw.yaml -l app.kubernetes.io/component=worker
   kubectl -n aigw rollout status deployment/aigw-worker
   kubectl apply -f aigw.yaml
   ```

`rollout status` returns when no old worker is left.
The new workers publish their policies and limits before they report ready, and an old worker that still ran may have published its own once more in between, so wait a minute before the last command if the new configuration must never meet the old rules.

Old `serve` pods take no new requests and finish their streams, for up to an hour.
The manifests contain neither a shadow nor a canary.
`kubectl -n aigw rollout undo deployment/aigw-serve` goes back.
