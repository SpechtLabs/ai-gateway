---
title: Deploy on Google Cloud
icon: mdi:google-cloud
---

This guide sets up the gateway on Cloud Run, with Cloud SQL for PostgreSQL and Memorystore for Valkey.
The Terraform files in `deploy/terraform` create everything.
[The parts and what each one does](../../understanding/architecture.md) explains the three roles and the two data stores, and [Scaling](../../project/design.md#scaling), in the design decisions, explains the sizes.

You need:

- a Google Cloud project with billing, and the right to administer it,
- a host name for the gateway, and a second one if the web UI should have its own, as in [One host name or two](#one-host-name-or-two),
- `gcloud`, `jq`, `cosign`, Docker and [OpenTofu](https://opentofu.org/docs/intro/install/) 1.11 or newer,
- accounts at the providers you want to use.

## Create the network, the data stores and the identities

1. Create a versioned bucket for Terraform's state:

   ```bash
   export PROJECT=example-project REGION=europe-west4
   gcloud auth application-default login
   gcloud storage buckets create "gs://$PROJECT-tfstate" --project "$PROJECT" \
     --location "$REGION" --uniform-bucket-level-access --public-access-prevention
   gcloud storage buckets update "gs://$PROJECT-tfstate" --versioning
   ```

1. Describe your setup:

   ```bash
   cd deploy/terraform
   cp terraform.tfvars.example terraform.tfvars
   ```

   Set the project, the region, the host names and, for deployments from GitHub, the ID of your repository.
   `gh api repos/OWNER/REPO --jq .id` prints it.
   Leave `image` and `config_object` out for now.

1. Create everything except the containers, which need a config that doesn't exist yet:

   ```bash
   tofu init -backend-config="bucket=$PROJECT-tfstate" -backend-config=prefix=aigw
   tofu apply -var platform=none
   ```

## Let the gateway into AWS and Azure

The gateway stores no keys for either cloud.
It signs in with its Google identity, and you tell each cloud which identity to trust.
`tofu output google_subjects` prints the numeric IDs to pass on.

- **AWS:** apply `deploy/terraform/aws` once per account.
  For models that need zero data retention, use an account of their own and set its retention mode to `none`.
  Then apply `deploy/terraform/aws/organization` from the organization's management account, so that nobody can change the mode.
- **Azure:** apply `deploy/terraform/azure`.
  It creates the app people sign in with, its roles, and a second app that calls Foundry.

Only people with a role can sign in.
List the Entra groups under `role_groups`, and name the groups that contain the people directly, because Entra ignores nested groups here.

## Store the secrets

Terraform creates the secrets without values, so that its state never contains one.

The sealing key protects encrypted reasoning on its way through the clients.
Cloud KMS encrypts it before it's stored:

```bash
KEY=$(tofu output -json config_values | jq -r '."sealing.keys[].kmsKey"')
openssl rand -base64 32 | tr -d '\n' |
  gcloud kms encrypt --key "$KEY" --plaintext-file=- --ciphertext-file=- |
  base64 | tr -d '\n' |
  gcloud secrets versions add aigw-sealing-key-1 --project "$PROJECT" --data-file=-
```

Add the key of Vercel's AI Gateway the same way, without the encryption, if you use it.
Otherwise remove `vercel-api-key` from `secrets`.

## Write the config

[Write your first configuration](../../getting-started/first-configuration.md) builds the file up from nothing, [Add providers and models](../configure/providers-and-models.md) adds your providers, and the [reference](../../reference/configuration.md) explains every key.
Start from [`config.example.yaml`](../../config.example.yaml) and add the addresses that `tofu output config_values` prints:

```yaml
server:
  publicURL: "https://ai.example.com"

admin:
  publicURL: "https://ai-admin.example.com"   # leave out if `domains` has no `admin`

state:
  redis:
    address: "<state.redis.address>"
    tls: true
    ca: "<state.redis.ca>"               # a file that Cloud Run mounts
    password: gcp-iam://                 # signs in as the service account

store:
  postgres:
    address: "<store.postgres.address>"
    database: aigw
    username: "${AIGW_POSTGRES_USER:-}"   # Cloud Run sets it for each role
    password: gcp-iam://
    tls: verify-ca
    ca: "<store.postgres.ca>"             # a secret that holds the instance's CA
    owner: aigw                           # owns the tables, `aigw migrate` creates it
    members:                              # the logins of `worker` and `admin`
      - "<store.postgres.username.worker>"
      - "<store.postgres.username.admin>"

sealing:
  active: key-1
  keys:
    - { id: key-1, secret: "gcp-sm://example-project/aigw-sealing-key-1", kmsKey: "<sealing.keys[].kmsKey>" }
```

Valkey and Cloud SQL sign their certificates with authorities of their own.
The two `ca` keys make the gateway trust each one for that server only; [the reference](../../reference/configuration.md) says what `verify-ca` proves for Cloud SQL.

Look up the model strings and the prices, which go into `config.lock.yaml`, and read that file.
Then join the two into one file and upload it.
The gateway gets the exact generation of the object, so a later upload changes nothing until you roll it out:

```bash
aigw config resolve --config config.yaml
aigw config bundle --config config.yaml > bundle.yaml
BUCKET=$(tofu output -json buckets | jq -r .config)
gcloud storage cp bundle.yaml "gs://$BUCKET/config.yaml"
GENERATION=$(gcloud storage objects describe "gs://$BUCKET/config.yaml" --format='value(generation)')
echo "gs://$BUCKET/config.yaml#$GENERATION"
```

## Start the gateway

1. Look up the digest of the image, and check who built it.
   No version has been released yet, so `v0.1.0` stands for the tag of the release you want; until there is one, `mise run image:push <repository>` in a clone of the repository builds the image for `linux/amd64` and `linux/arm64`, pushes it to the repository you name, such as `registry.example.com/team/ai-gateway`, and prints its name with the digest.

   ```bash
   IMAGE=ghcr.io/spechtlabs/ai-gateway
   DIGEST=$(docker buildx imagetools inspect "$IMAGE:v0.1.0" --format '{{.Manifest.Digest}}')
   cosign verify \
     --certificate-identity https://github.com/SpechtLabs/ai-gateway/.github/workflows/release.yaml@refs/heads/main \
     --certificate-oidc-issuer https://token.actions.githubusercontent.com \
     "$IMAGE@$DIGEST"
   echo "$DIGEST"
   ```

1. Put the image and the config into `terraform.tfvars`.
   The image name starts with the output `image_repository`, which is a mirror of `ghcr.io` in your project:

   ```hcl
   image         = "<image_repository>/spechtlabs/ai-gateway@sha256:<digest>"
   config_object = "gs://example-project-aigw-config/config.yaml#<generation>"
   ```

1. Create the database schema, then start the rest:

   ```bash
   tofu apply -target='module.cloudrun[0].google_cloud_run_v2_job.migrate'
   gcloud run jobs execute aigw-migrate --project "$PROJECT" --region "$REGION" --wait
   tofu apply
   ```

1. Create the DNS records.
   Each host name points to `tofu output load_balancer_ip`, and `tofu output dns_authorizations` lists the CNAME records the certificates wait for.

Terraform ignores later changes to the image and the config.
[Roll out a new version](rollout.md) describes how to change them.

## One host name or two

With `admin` in `domains`, the web UI and the usage API have a host name of their own, which `admin_allowed_cidrs` can keep inside your network while the API stays open to pipelines.

Without it, one host name serves everything: the load balancer sends `/ui/`, `/api/` and `/auth/` to the admin role and every other path to the gateway.
People then open `https://ai.example.com/ui/`, and `aigw login https://ai.example.com` finds the sign-in there.
Leave `admin.publicURL` out of the config in that case.

On Kubernetes, the ingress you bring needs the same three path rules.

## One process

`aigw all` runs the gateway, the web UI and the worker in one container, on one port.
That is enough for a trial next to the gateway you run today, or for a small team: one Cloud Run service, no load balancer rules by path, and no migration job.
[Run a trial beside your gateway](trial.md) does exactly that with a Terraform module, and shares nothing with the gateway that is there except its service account.

```bash
gcloud run deploy aigw --project "$PROJECT" --region "$REGION" \
  --image "<image_repository>/spechtlabs/ai-gateway@sha256:<digest>" \
  --args=all,--migrate,--config,"gs://example-project-aigw-config/config.yaml#<generation>" \
  --port 8080 --min-instances 1 --no-cpu-throttling
```

The service needs what the three services have between them: the network that reaches Redis and Postgres, the service account, and the secrets.
The worker's jobs run between requests, so the instance has to keep its CPU (`--no-cpu-throttling`) and must not scale to zero.

In the config, leave `admin.publicURL` out, since one address serves everything, and give `store.postgres.username` a login that owns the tables: the process uses this one login for the jobs, for the web UI and, with `--migrate`, for changes to the tables.
Three services with a login each keep those rights apart, which is one reason to leave this setup behind.

It stops being the right setup when any of this matters:

- A new version restarts everything at once. Open streams still finish, but the web UI and the jobs pause with them.
- More instances for more inference traffic also start more copies of the web UI and the jobs. The jobs take turns and stay correct, yet every instance holds their connections to Postgres.
- A burst of inference traffic and a heavy query in the web UI share one CPU and one memory limit.

Moving on needs no change to the data: start `aigw serve`, `aigw worker` and `aigw admin` with the same config, send the three path rules of [one host name](#one-host-name-or-two) to the admin role, and stop the one process.
The local stack in `deploy/compose.yaml` keeps the three roles apart, because that is the setup it is there to test.

## Limit who can reach it

Without further settings, everyone on the internet can reach the gateway's host names, and the gateway refuses whoever has no valid token.
Two variables add a network boundary in front of that:

```hcl
api_allowed_cidrs   = ["192.0.2.0/24", "198.51.100.0/24"] # the company's proxy, the runners of its pipelines
admin_allowed_cidrs = ["192.0.2.0/24"]
```

A request from another network gets status 403 from the load balancer and never reaches the gateway.
Set `api_allowed_cidrs` when pipelines sign in with tokens of a public issuer such as GitHub: the token proves which repository runs, and the network proves that it runs on your runners.

Allowed networks have no limit per address.
A company proxy sends thousands of people from a few addresses, so a limit per address would stop all of them at once, and the gateway limits each person itself.
Without an allowlist, `requests_per_minute_per_ip` stops floods from one address.

## Share the address with other services

A collector or a download page that used to live under the same host name can keep its path.
Create its backend service yourself, and name it:

```hcl
extra_paths = [
  { paths = ["/static/*"], backend_service = google_compute_backend_service.downloads.id },
]
```

Every other path of the API host goes to the gateway.
The backend service brings its own security policy, because the gateway's rules don't apply to it.

## Keep prompts and answers

Skip this unless you mean to set `store.content` to `redacted` or `full`, and read [Stored content is a setting](../../understanding/data.md#stored-content-is-a-setting) first: it says what your users have to be told and how much room the content takes.

The replicas seal stored content with the sealing keys, and the `admin` role opens it for a reader, so `admin` needs the keys as well.
In the Terraform that is one variable and one more role on each sealing secret:

```hcl
stored_content = true

secrets = {
  "sealing-key-1"  = ["serve", "admin"]
  "vercel-api-key" = ["serve", "worker"]
}
```

`stored_content` lets the `admin` service account use the KMS key that protects the sealing keys.
A plan in which a secret named `sealing-*` leaves `admin` out is refused, so the two can't drift apart.
Apply this before the config changes, or the `admin` role doesn't start: it reads the keys at startup once content is kept.

Then set `store.content`, `store.keepContent` and `auth.contentReaders` in the config and roll it out.
Check the disk of Cloud SQL and the memory of Valkey against the figures of that page before the first busy day.

## Check that it works

A request without a token has to be refused by the gateway itself:

```bash
curl -s -o /dev/null -w '%{http_code}\n' https://ai.example.com/v1/models
```

`401` means that DNS, the certificate, the load balancer and the gateway work.
Don't test `/healthz` from outside, because Cloud Run reserves some paths that end in `z`.

Then sign in and send a request:

```bash
aigw login https://ai.example.com
curl https://ai.example.com/v1/messages -H "Authorization: Bearer $(aigw token)" \
  -d '{"model":"claude-haiku-5-5","max_tokens":50,"messages":[{"role":"user","content":"Hi"}]}'
```

A 403 that says no provider confirms zero data retention means that the worker has no proof.
Its log names the upstream and the reason.

## Use data stores you created yourself

Skip this if Terraform created Valkey and Cloud SQL: `config_values` then has the right keys.
[`state`](../../reference/configuration.md#state) and [`store`](../../reference/configuration.md#store) list every key used here.

A managed Redis signs its certificate with authorities of its own, which no system knows, so it needs `state.redis.ca`.
Providers add a new authority long before the old one ends, so keep every authority they list in the bundle.

For Memorystore for Redis with in-transit encryption, the TLS port is 6378 and the password is the instance's AUTH string:

```yaml
state:
  redis:
    address: "10.0.0.3:6378"
    password: "gcp-sm://my-project/redis-auth"
    tls: true
    ca: "gcp-sm://my-project/redis-ca"
```

Store every certificate that `gcloud redis instances describe NAME --region REGION` lists under `serverCaCerts` as the secret, one after the other.
Memorystore for Valkey speaks TLS on its usual port, 6379, and lists its authorities with `gcloud memorystore instances get-certificate-authority`.
Google's documentation doesn't say which names or addresses these certificates are for.
Its own Go example dials the instance's IP address and sets no name, which only works if the certificate is for that address, so start without `redis.serverName`.
If the gateway then reports that the certificate is for another name, the message lists the names it is for; set `redis.serverName` to one of them.

A Memorystore for Valkey with IAM authorization has no password to store.
Give the service account the role `roles/memorystore.dbConnectionUser` and set the password to `gcp-iam://`:

```yaml
state:
  redis:
    address: "10.0.0.5:6379"
    password: "gcp-iam://"
    tls: true
    ca: "gcp-sm://my-project/valkey-ca"
```

Keep `tls: true`: without it the token crosses the network in the clear.
Other projects that sign in this way report that Memorystore throttles sign-ins with a token, for example the [README of Envoy's rate limit service](https://github.com/envoyproxy/ratelimit/blob/main/README.md).
We haven't measured it, so take it as an assumption: replicas that all start in the same second may see a few refused connections before the next attempt works.

A Cloud SQL instance signs its certificate with an authority of its own by default, one for each instance.
Unless the instance uses Private Service Connect, that certificate carries no DNS name to check.
Because the authority signs for this one instance, `verify-ca` proves the server:

```yaml
store:
  postgres:
    address: "10.0.0.5:5432"
    username: "aigw"
    password: "gcp-sm://my-project/aigw-db-password"
    tls: verify-ca
    ca: "file:///etc/aigw/server-ca.pem"
```

`gcloud sql instances describe NAME --format "value(serverCaCert.cert)"` prints the authority, and `gcloud sql ssl server-ca-certs list --format "value(cert)" --instance NAME` prints all of them during a rotation.
An instance with the shared authority, or with one of your own, has a certificate for its DNS name: use `verify-full` there and set `postgres.serverName` to the name that `gcloud sql instances describe` shows under `dnsNames`, unless `address` already is that name.
To sign in without a password, give the service account the role `roles/cloudsql.instanceUser`, add it as a database user, and set `username` to its email address without `.gserviceaccount.com` and `password` to `gcp-iam://`.
No client certificate is needed unless the instance asks for trusted client certificates, which the gateway doesn't support.

## Run it on Kubernetes instead

With `platform = "none"` and `kubernetes` set, Terraform creates the network, the data stores and the identities, and leaves the containers to you.
`deploy/kubernetes/base` contains them, and `deploy/kubernetes/gke` is an example overlay to copy.
The overlay needs a metrics adapter for scaling on open streams, and a load balancer, which it doesn't include.
`state.redis.ca` and `store.postgres.ca` are empty in `config_values` then. Put the outputs `valkey_ca_certificates` and `database_ca_certificate` into a ConfigMap named `aigw-ca`, as `valkey.pem` and `database.pem`, and name the files in the config: `file:///etc/aigw/ca/valkey.pem` and `file:///etc/aigw/ca/database.pem`.
