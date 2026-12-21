---
title: Run a trial beside your gateway
order: 15
icon: mdi:source-branch
---

You run LiteLLM, or another gateway, on Google Cloud, and you want to send real coding-agent traffic through this one without touching what runs.
This guide adds the gateway to the same project as one Cloud Run service with its own data stores, routes one host name of your load balancer to it, and takes it away again.

::: warning Nobody has run this on Google Cloud
The Terraform module in this guide was planned against a mock provider only, and one of its steps depends on code that is still being written.
[What nobody has run yet](#what-nobody-has-run-yet) lists the gaps. Read it before you plan a date.
:::

## What is shared and what is not

The trial shares one thing with the gateway you run today: **the service account**.

That is what makes it cheap.
Your roles at AWS and your app at Azure trust the numeric ID of that account, so a second service that runs as the same account signs in at both without a change there.
This gateway asks Google for an identity token with the audience `sts.amazonaws.com` for AWS and `api://AzureADTokenExchange` for Azure.
If your role or your federated credential was set up for another audience, that is the one thing to add at the provider.
Oracle signs requests with the key of a user, and the account can already read that key in Secret Manager.

Everything else is new and belongs to the trial alone:

| Part | The trial gets |
|---|---|
| Network | A network and a subnet of its own, by default `10.90.0.0/24` |
| Valkey | An instance of its own, `SHARED_CORE_NANO` unless you say otherwise |
| Postgres | A Cloud SQL instance of its own, with daily backups |
| Secrets | Three new ones: the sealing key, which Terraform makes without writing it to its state, and the two certificate authorities, which are public |
| Passwords | None. The service signs in to Postgres and to Valkey as the service account |
| Service | One Cloud Run service that runs [`aigw all`](../reference/commands.md#aigw-all): inference, web UI and background jobs in one process, reachable only through a load balancer |

The module also gives the shared account two roles in the project, `roles/cloudsql.instanceUser` and `roles/memorystore.dbConnectionUser`, and read access to the three new secrets.
Those grants are additions, and they leave with the module.

Budgets, usage and sessions of the trial are its own.
Nothing is read from your current gateway, and nothing is written to it.

## Before you start

You need:

- [OpenTofu](https://opentofu.org/docs/intro/install/) 1.11 or newer, or the Terraform stack that holds your current gateway, with the Google provider at version 8.12 or newer,
- a load balancer of the kind `EXTERNAL_MANAGED`, which is the global external Application Load Balancer. The module's backend service doesn't fit a classic one,
- an Artifact Registry repository the project can pull from, and a bucket the service account can read,
- the email address of the service account your gateway runs as,
- Docker with `buildx`, and [mise](https://mise.jdx.dev),
- the `aigw` binary on your machine, for `aigw config validate`, `aigw login` and `aigw setup` below. [Get `aigw`](../getting-started/connect-a-client.md#get-aigw) builds it from the repository as `bin/aigw`.

## Build and push the image

No version has been released yet, so build the image from the repository:

```console
$ mise run image:push europe-west4-docker.pkg.dev/example-project/images/ai-gateway
europe-west4-docker.pkg.dev/example-project/images/ai-gateway@sha256:<digest>
```

The task builds for `linux/amd64` and `linux/arm64`, pushes under the version `git describe` prints, and ends with the image and its digest.
Keep that last line: the module refuses an image without a digest, so that a moved tag can't change what runs.

## Call the module

Add this to the stack that holds your load balancer:

```hcl
module "aigw_trial" {
  source = "github.com/SpechtLabs/ai-gateway//deploy/terraform/modules/small?ref=<commit>"

  project_id      = "example-project"
  region          = "europe-west4"
  name            = "aigw-trial"
  service_account = "gateway@example-project.iam.gserviceaccount.com"

  image = "europe-west4-docker.pkg.dev/example-project/images/ai-gateway@sha256:<digest>"
  # config_object comes with the second apply

  # security_policy = google_compute_security_policy.existing.id
}

output "aigw_trial" {
  value = module.aigw_trial.config_values
}
```

`name` is the prefix of everything the module creates, so pick one that nothing in the project has.
`subnet_cidr` must not overlap a network you will peer this one with.
`security_policy` puts the trial behind the Cloud Armor policy of your load balancer, which is the simple way to keep it inside your network.

`scim = { enabled = true }` adds a second backend service for `/scim/v2` and `/scim/v2/*`, in the output `scim_backend_service_id`, if your identity provider is to provision users and groups, as in [Provision users and groups with Entra](provision-users-and-groups.md).

The service can't start before its config exists, and the config needs the addresses of the data stores.
So the module works in two steps.
Without `config_object` it creates the network, the database, Valkey, the secrets and the backend service, and leaves the Cloud Run service out:

```bash
tofu apply
tofu output -json aigw_trial
```

## Write the config

The output `aigw_trial` of the first apply is `config_values`, in the shape of the config.
Put it in as it is, and add your own sign-in and your providers:

```yaml
server:
  publicURL: "https://ai-trial.example.com"   # the host name people will use

state:
  redis:
    address: "<state.redis.address>"
    tls: true
    ca: "gcp-sm://example-project/aigw-trial-valkey-ca"
    password: "gcp-iam://"                    # signs in as the service account

store:
  postgres:
    address: "<store.postgres.address>"
    database: aigw
    username: "<service-account>@example-project.iam"
    password: "gcp-iam://"
    tls: verify-ca                            # the instance's own authority signed the certificate
    ca: "gcp-sm://example-project/aigw-trial-database-ca"

sealing:
  active: key-1
  keys:
    - { id: key-1, secret: "gcp-sm://example-project/aigw-trial-sealing" }

auth:
  issuers:
    - name: entra
      issuer: "https://login.microsoftonline.com/<tenant>/v2.0"
      audiences: ["<client-id>"]              # the app people sign in with today
      userClaim: oid
      nameClaim: preferred_username
      groupsClaim: roles
    - name: github-actions
      issuer: "https://token.actions.githubusercontent.com"
      audiences: ["<audience-your-pipelines-ask-for>"]
      match: { repository_owner_id: "<numeric-id>" }
      userClaim: repository
      groups: [ci]
  adminGroups: [admin]

upstreams:
  bedrock:
    type: bedrock
    region: us-east-1
    role: "arn:aws:iam::<account>:role/<the-role-your-gateway-takes-on>"
  foundry:
    type: foundry
    resource: "<resource>"
    tenantID: "<tenant>"
    clientID: "<client-id-of-the-app-that-calls-foundry>"
  oracle:
    type: oracle
    region: us-chicago-1
    compartment: "ocid1.compartment.oc1..<id>"
    signing:
      tenancy: "ocid1.tenancy.oc1..<id>"
      user: "ocid1.user.oc1..<id>"
      fingerprint: "<fingerprint>"
      privateKey: "gcp-sm://example-project/<the-secret-that-holds-the-key-today>"
```

Three things carry the takeover:

- **The issuers accept the tokens people already have.** The audience is the client ID of the app they sign in with today, `oid` is the person, and `roles` are the groups. Whoever can use your current gateway can sign in at the trial with the same account. What they may do there is up to `modelAccess` and `budgets` of this config.
- **The upstreams name the role and the app that exist.** Nothing is created at AWS or Azure.
- **The Oracle key stays where it is.** The config holds a reference to the secret, never the key.

Leave `admin.publicURL` out: one process serves everything on one address.

The rest of the file, `models`, `routes`, `modelAccess` and `budgets`, is yours to write.
[Write the configuration](configure.md) builds it up, and [Move over from LiteLLM](migrate-from-litellm.md#where-each-setting-goes) maps each LiteLLM setting to its key, so that the trial offers the model names your clients already use.
For a first trial, grant the models to one group and give `modelAccess.default` an empty list, so that nobody outside that group spends anything:

```yaml
modelGroups:
  general: ["*"]

modelAccess:
  default: []
  grants:
    - { group: engineering, models: [general] }
```

Look up the model strings and the prices, which go into a lock file next to the configuration, and read that file.
Then join the two into one file and upload it.
The module wants the exact generation of the object, so a later upload changes nothing until you apply it:

```bash
aigw config resolve --config aigw.yaml            # signs in to the providers; --public doesn't
aigw config bundle --config aigw.yaml > bundle.yaml
gcloud storage cp bundle.yaml gs://example-project-config/aigw-trial.yaml
gcloud storage objects describe gs://example-project-config/aigw-trial.yaml --format='value(generation)'
```

## Start the service

Put the uploaded object with its generation into the module block, and apply again:

```hcl
  config_object = "gs://example-project-config/aigw-trial.yaml#<generation>"
```

```bash
tofu apply
```

This second apply creates the Cloud Run service.
It runs `aigw all --migrate`, so its first start creates the tables, and it reports ready once the inference API and the web UI can both answer.
A later change of the config is the same two moves: upload, then apply with the new generation.

## Route to it

The service takes traffic from a load balancer and from nowhere else.
`module.aigw_trial.backend_service_id` is what a rule of your URL map points to, and you have two ways to write that rule.

**A host name of its own** keeps the two gateways apart in the browser too:

```hcl
host_rule {
  hosts        = ["ai-trial.example.com"]
  path_matcher = "aigw-trial"
}

path_matcher {
  name            = "aigw-trial"
  default_service = module.aigw_trial.backend_service_id
}
```

The host name needs a DNS record and a place on the load balancer's certificate.
Inference, the web UI under `/ui/`, the usage API and the sign-in all work, because the gateway sees the paths it expects.
`server.publicURL` has to be this host name: the gateway refuses requests that arrive under another one.

**A path prefix on the host name you have** needs no DNS record and no certificate:

```hcl
path_rule {
  paths   = ["/aigw-trial", "/aigw-trial/*"]
  service = module.aigw_trial.backend_service_id

  route_action {
    url_rewrite {
      path_prefix_rewrite = "/"
    }
  }
}
```

The load balancer has to strip the prefix, because the gateway serves `/v1/messages` and not `/aigw-trial/v1/messages`.
Put the prefix into `server.publicURL`, such as `https://ai.example.com/aigw-trial`.
The web UI, its sign-in and what the gateway tells `aigw login` and `aigw setup` then use it, and the redirect address to register is `https://ai.example.com/aigw-trial/auth/callback`.

The two gateways share an address this way, and a browser treats them as one site.
The session cookie goes only to the prefix, but a script on a page of the other gateway could still ask this one for data as the person who is signed in.
Choose it if you trust both, and a host name of its own for anything that stays.

## Point one client at it

On your own machine first:

```bash
aigw login https://ai-trial.example.com
aigw setup
aigw status
```

`aigw setup` replaces the address your coding agents had and remembers it.
[Connect your coding agents](../getting-started/connect-a-client.md#if-you-used-another-gateway-before) says what it changes in each file.
Going back is one command, which puts the old entries in place again:

```bash
aigw setup --remove
```

Work through the trial for a day before you invite anyone.
A person who joins needs the group you granted the models to, and the two commands above.

## Watch it

- **The web UI** at `https://ai-trial.example.com/ui/` shows your sessions and requests as you work. With a group in `auth.adminGroups` you see everyone's.
- **Each request** says why it went where it went: open it in the web UI and read **Why it went here**, or run `aigw usage explain <request ID>`. Both list every provider of the route with the reason it was called or left out, and every call with its status, its times and what followed it. [Why a request went where it went](../understanding/request-path.md#why-a-request-went-where-it-went) has every reason. A request that needed a second provider is the thing to look for in a trial: it tells you whether a session survives a move.
- **Providers** in the web UI adds those calls up per provider, with failovers and the times a model was taken out.
- **Cost.** Compare `aigw usage get --everyone --by upstream --since 7d` with what the providers report for the same days. The trial uses the accounts of your current gateway, so the provider's total holds both; compare by day and model, on a day when you know what went through the trial.
- **The log** of the Cloud Run service has one line per request, without prompts.

The trial has no alerts and no dashboard of its own.
[Watch the gateway](observe.md) shows how to add the dashboard if the trial lasts.

## Take it away again

1. Run `aigw setup --remove` on every machine that was connected.
1. Remove the rule from your URL map and apply, so that nothing routes to the service.
1. The database and Valkey refuse to be deleted. Set `deletion_protection = false` in the module block and apply.
1. Remove the module block and its output, and apply again.

What is gone then: the service, the network, Valkey, the Cloud SQL instance with the trial's usage, the three secrets, and the two project roles of the service account.
If you want the usage of the trial, export it before step 3, for example with `aigw usage get --everyone --by day,model,user --output json`.

What stays: the service account and everything it could do before, the image in your registry, the config object in your bucket, and the DNS record and certificate of the host name, if you made them.
Nothing at AWS, Azure or Oracle was changed, so nothing there has to be undone.

To go on instead of going back, the trial's database is a real one: [Go live](go-live.md) starts from where you are, and [One process](deploy-google-cloud.md#one-process) says when one service stops being enough.

## What nobody has run yet

- **Nothing in this guide ran on Google Cloud.** The module passes `tofu validate` and its plan test, in which the Google provider is a mock. The first real `tofu apply` will find what a mock can't: quotas, API enablement, the time Cloud SQL and Valkey take, and whether the backend service of the first apply can exist before the service behind it.
- **The sign-in to Valkey as the service account has not met Memorystore.** The module creates Valkey with IAM authorization only and puts `password: "gcp-iam://"` into `config_values`. The gateway's tests run the sign-in against a metadata server of their own and a Valkey that takes the token as its password. Three things in it don't come from Google's own page and are unproven until a real instance has answered:
  - the user name, `default`, and the scope of the token, `cloud-platform`, which are what the [Google Cloud module of the Valkey client for Go](https://github.com/valkey-io/valkey-go/blob/main/valkeygcp/README.md) uses. If Memorystore wants another user, set `state.redis.username`; the scope is fixed in the code;
  - the life of a connection. A token is good for an hour and a connection signs in once, so the gateway replaces each connection after 30 minutes. What Memorystore does with a connection whose token has expired is not something the tests can show;
  - how many sign-ins Memorystore takes at once when every replica starts in the same second.
- **No real provider has answered through this gateway in a test.** That your existing role and app accept this gateway's tokens follows from how the trust is written in `deploy/terraform/aws` and `deploy/terraform/azure`; if yours were written by hand, compare the audiences.
- **The two rules for the URL map are examples.** They follow the Google provider's documentation and were not applied.

[What is proven so far](../plan.md#what-is-proven-so-far) has the state of everything else.
