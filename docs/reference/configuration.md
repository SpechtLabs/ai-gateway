---
title: Configuration
order: 5
icon: mdi:file-cog
---

The gateway reads one YAML file, named by `--config` or `AIGW_CONFIG`, or `aigw.yaml` in the working directory.
The value is a path, or `gs://bucket/object#generation` for an object in Cloud Storage.

This page lists every key in the order of [`config.example.yaml`](../config.example.yaml).
`aigw config schema` prints the same structure as a JSON Schema; where this page and the schema disagree, the schema is right, because it comes from the code.
[Write the configuration](../guides/configure.md) builds a file step by step.

## Rules for the whole file

- A key the gateway doesn't know is an error, and it doesn't start.
- `${NAME}` is replaced by the environment variable `NAME`, and `${NAME:-default}` falls back to a default. A variable without a default that isn't set is an error. Comments are left alone.
- An environment variable named after a key outside of a list overrides it: `AIGW_` plus the path in upper case with `_` between the parts, such as `AIGW_STATE_REDIS_ADDRESS` for `state.redis.address`.
- Durations are written as `90s`, `10m` or `2h`. A share is written with a percent sign, such as `80%`.
- Money is in US dollars. Prices are per million tokens.
- A secret is never a value. Fields that hold one take a reference:

| Reference | Reads |
|---|---|
| `env://NAME` | The environment variable `NAME` |
| `file:///path` | A mounted file |
| `gcp-sm://project/name` | The latest version of a secret in Google Secret Manager. `gcp-sm://project/name/version` pins one |
| `gcp-iam://` | Only for `store.postgres.password` and `state.redis.password`: signs in with the identity of the platform instead of a password |

Patterns in lists of models use `*` for any run of characters, as in `claude-*`.

## `development`

`development: true` allows what is unsafe in production: upstreams of type `mock`, issuers without TLS, and upstreams without a credential.
Default: `false`.

## `server`

The role `serve`, which answers inference requests.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `publicURL` | string | empty | The address clients use. When set, requests for another host name get status 421. It can have a path, such as `https://ai.example.com/aigw`, if a proxy takes that path away before it passes a request on |
| `listen` | string | `:8080` | Address to listen on |
| `maxBodyMiB` | number | `64` | Largest request body |
| `maxBufferedMiB` | number | `1024` | Request bodies one replica holds at a time. Above it, new requests get 503 |
| `maxConcurrentPerUser` | number | `20` | Requests one user may have in flight. This bounds how far a user can overspend a budget |
| `drainDelay` | duration | `5s` | How long a replica keeps serving after it reported not ready, so that the load balancer notices |
| `drainTimeout` | duration | `10m` | How long open streams may take to finish at shutdown |

## `worker`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `listen` | string | `:8081` | Address of the health endpoints and `/metrics` |
| `reapInterval` | duration | `2s` | Pause between searches for dead replicas |
| `proofInterval` | duration | `1m` | Pause between checks of what each upstream stores |

## `admin`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `listen` | string | `:8082` | Address to listen on |
| `publicURL` | string | empty | The address people open, which the sign-in redirects to. Empty uses the gateway's address, for one address behind a proxy |
| `support.name` | string | `Support` | What the web UI calls the people to ask for help, such as a team or a chat channel |
| `support.url` | string | empty | Where that link leads: an `https://` page or a `mailto:` address. The web UI shows it where it tells somebody that a budget is used up or a model isn't theirs. Empty shows no link |

## `state`

The shared state in Redis or Valkey, without cluster mode.
The oldest versions the gateway is tested with are Redis 7.2 and Valkey 8.

Run it with `maxmemory-policy noeviction`: usage events wait there until a worker has stored them, and the keys of open requests and of this window's spend have an end date, which makes them the first to go under any other rule.
A managed Redis often starts with `volatile-lru`.
The workers read the rule every 15 seconds and warn in the log while it is another one, and `aigw_redis_evicts` is 1.
The gateway keeps running, because nothing is dropped before Redis is full.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `redis.address` | string | required | `host:port`. With TLS, the port that speaks TLS |
| `redis.username` | string | empty | Optional. With `password: gcp-iam://` an empty name means `default` |
| `redis.password` | reference | empty | Optional. `gcp-iam://` signs in as the platform's identity |
| `redis.tls` | boolean | `false` | Encrypts the connection and checks the certificate of Redis. Nothing turns the check off |
| `redis.ca` | reference | empty | The certificate authorities that signed the certificate of Redis, as PEM with one or more certificates. Empty means the authorities of the system. Needs `tls: true` |
| `redis.serverName` | string | host of `address` | The name or IP address the certificate has to be for. Needs `tls: true` |

A managed Redis signs its certificate with authorities of its own, which no system knows, so it needs `redis.ca`.
The reference is read again when a connection opens, at most once a minute, so new authorities count without a restart; connections that are open stay as they are.
Providers add a new authority long before the old one ends: keep every authority they list in the bundle.
If the bundle can't be read for a while, the last one that worked stays in use.

With `redis.ca` set, the gateway checks Redis against that bundle and nothing else, and no other connection trusts it.
The `SSL_CERT_DIR` environment variable with a directory that holds the certificate still works, and `redis.ca` can stay empty then. It widens the trust, though: every connection of the process accepts a certificate from that authority, the ones to providers and to the identity provider included.
The same holds for `store.postgres.ca`.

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

The gateway then signs in as the user `default` with an access token of the service account, and asks for a current token for every connection it opens.
A token is valid for an hour and a connection signs in once, so the gateway replaces every connection after half an hour.
Keep `tls: true`: without it the token crosses the network in the clear.
Other projects that sign in this way report that Memorystore throttles sign-ins with a token, for example the [README of Envoy's rate limit service](https://github.com/envoyproxy/ratelimit/blob/main/README.md).
We haven't measured it, so take it as an assumption: replicas that all start in the same second may see a few refused connections before the next attempt works.

## `store`

Postgres, which only the roles `admin`, `worker` and `migrate` use.
`serve` never gets a login.
The oldest version the gateway is tested with is Postgres 17.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `postgres.address` | string | empty | `host:port`, or `/cloudsql/project:region:instance` |
| `postgres.database` | string | `aigw` | Name of the database |
| `postgres.username` | string | empty | The login |
| `postgres.password` | reference | empty | `gcp-iam://` signs in as the platform's identity |
| `postgres.tls` | string | `verify-full` | `disable`, `require`, `verify-ca` or `verify-full`. Only the last two check who answers: `verify-ca` that a known certificate authority signed the server's certificate, `verify-full` also that the certificate is for the server's name |
| `postgres.ca` | reference | empty | The certificate authorities that signed the certificate of Postgres, as PEM with one or more certificates. Empty means the authorities of the system. Needs `verify-ca` or `verify-full`. Read again when a connection opens, like `state.redis.ca` |
| `postgres.serverName` | string | host of `address` | The name the certificate has to be for. Needs `verify-full` |
| `postgres.owner` | string | empty | Database role that owns the tables, if every role of the gateway has its own login. `aigw migrate` creates it |
| `postgres.members` | list | empty | Logins that act as the owner. `aigw migrate` grants them the role |
| `postgres.migrate` | string | `job` | Who brings the tables up to date. `job`: only `aigw migrate`, and the other roles refuse to start on tables that are too old. `auto`: the `admin` and `worker` roles do it when they start, which suits a small deployment |
| `keepEvents` | duration | `9600h` | How long single usage events are kept, 400 days by default |
| `keepRefusals` | duration | `720h` | How long the gateway keeps [why it refused a request](../understanding/request-path.md#why-a-request-went-where-it-went) before it started, 30 days by default. A worker deletes older ones. Zero and negative durations are refused when the gateway starts, because nothing would ever be deleted |
| `content` | string | `none` | Whether the gateway keeps prompts and answers in Postgres: `none`, `redacted` or `full`. Read [stored content is a setting](../understanding/data.md#stored-content-is-a-setting) before you change it. Both need `sealing.keys`, for the `serve` and the `admin` role, and `full` needs `auth.contentReaders` |
| `keepContent` | duration | `72h` | How long stored content is kept. A worker deletes it after that |
| `maxContentBytes` | integer | `262144` | How much of the texts of each stored body is kept, up to 4194304. A longer body is cut inside its texts, marked, and stays JSON |

A Cloud SQL instance signs its certificate with an authority of its own by default, one for each instance.
Unless the instance uses Private Service Connect, that certificate carries no DNS name to check. Because the authority signs for this one instance, `verify-ca` proves the server:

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

## `sealing`

Keys for encrypted content that travels through the clients, explained in [failover](../understanding/failover.md#sealing).
A route with more than one upstream needs at least one key.
[Stored content](../understanding/data.md#stored-content-is-a-setting) is sealed with the same keys, so `store.content` needs one too, and then the `admin` role reads them as well.

| Key | Type | Meaning |
|---|---|---|
| `active` | string | ID of the key for new content |
| `keys[].id` | string | Names the key inside the sealed content |
| `keys[].secret` | reference | 32 random bytes in base64, from `openssl rand -base64 32` |
| `keys[].kmsKey` | string | Set when the secret is encrypted with this Cloud KMS key |

Every key in the list can be read.
Keep an old one for 90 days after it was last active, because a lost key loses compacted conversations.

## `auth`

| Key | Type | Meaning |
|---|---|---|
| `issuers` | list | The accepted OIDC issuers. At least one |
| `adminGroups` | list | Groups that may change things in the admin API and the web UI: roles of the token by name, and SCIM groups [by object ID only](../understanding/users-and-groups.md#where-groups-come-from) |
| `viewerGroups` | list | Groups that may read everyone's usage, named like `adminGroups` |
| `contentReaders` | list | Groups whose admins may read the prompts and answers that `store.content` keeps, named like `adminGroups`. Empty means nobody. Every read is written to the audit log |
| `login` | object | The app people sign in to the web UI with. What it leaves out comes from the first issuer and its first audience |
| `cli` | object | The public app `aigw login` uses. What it leaves out comes from `login` |
| `users.create` | string | `signIn` or `provisioned`. `signIn`, the default, makes everyone with a valid token a user at their first request. `provisioned` refuses a valid token of a person the identity provider didn't send by SCIM, with the code `account_not_provisioned`. It needs `scim` |
| `users.serviceAccounts` | list | Callers that get in without being provisioned, such as applications with client credentials: a user ID like `entra:<object ID>`, the ID without the issuer, or a sign-in name |

### `auth.issuers[]`

| Key | Type | Meaning |
|---|---|---|
| `name` | string | Identifies the issuer in user IDs and logs, without a colon. A user ID is `name:claim` |
| `issuer` | string | The exact `iss` claim. It needs `https` outside `development` |
| `jwksURL` | string | Where the signing keys are. Empty asks the issuer's discovery document. The keys are loaded again every hour, and for a token with an unknown signature at most once in 10 seconds |
| `audiences` | list | Accepted `aud` values, of which one has to match. Required |
| `userClaim` | string | The claim that identifies a person for good, such as `oid` for Entra. Required |
| `nameClaim` | string | The claim shown to people |
| `groupsClaim` | string | The claim that lists the person's groups, such as `roles` for Entra app roles |
| `groups` | list | Groups given to everyone of this issuer |
| `match` | map | Claims that must have exactly this value |
| `maxTokenAge` | duration | Refuses older tokens, whatever their expiry says. Empty accepts any age |

### `auth.login` and `auth.cli`

| Key | In | Meaning |
|---|---|---|
| `issuer` | both | Name of the issuer, or its address |
| `clientID` | both | The app at the issuer |
| `clientSecret` | `login` | Optional reference. Without one, the app signs in with the platform's identity token |
| `scopes` | both | Requested at sign-in. Empty asks for `openid`, `email`, `profile` and `offline_access` in `cli` |
| `token` | `cli` | The token `aigw token` sends: `access`, or `id` for issuers whose access tokens aren't JWTs. Default: `access` |

The gateway tells the client ID of `cli` to anyone who asks `/.well-known/ai-gateway`, so that app has to be a public client without a secret.
It needs `http://localhost:8765/callback` as a redirect address, and the web UI's app needs `<admin address>/auth/callback`.

## `scim`

The server an identity provider sends users and groups to, under `/scim/v2/` on the address of the `admin` role and of `aigw all`.
It is on when `issuer` is set, and then needs at least one of `federation`, `tokens` and `issuers`.
[Provision users and groups with Entra](../guides/provision-users-and-groups.md) walks through it.

| Key | Type | Meaning |
|---|---|---|
| `issuer` | string | Name of the issuer in `auth.issuers` whose users arrive by SCIM |
| `members` | string | What happens to a group member the identity provider names before it sent the user. `lenient`, the default, keeps the member until the user arrives. `strict` refuses the request |
| `trustedProxies` | number | How many addresses your own proxies add to the end of `X-Forwarded-For`. The address in front of them is the sender of a token request, for the limit and the audit log of `/scim/v2/oauth/token`. `0`, the default, never reads the header and takes the address the connection comes from |
| `tokens` | list | References to static bearer tokens. At most two, so that one can be replaced without a gap |
| `issuers` | list | Issuers whose signed tokens are accepted as they are, with the keys of `auth.issuers[]` above. `name` and `audiences` are required, and `userClaim` isn't needed. An issuer of Microsoft Entra has to have the ID of your tenant in its address, because [every tenant sends the same audience](../guides/provision-users-and-groups.md#the-token-entra-issues-itself) |
| `federation.issuer` | string | The exact `iss` claim of the assertion the identity provider signs. Setting it turns the federation on, with the token endpoint `/scim/v2/oauth/token` |
| `federation.jwksURL` | string | Where the signing keys are. Empty asks the issuer's discovery document |
| `federation.audience` | string | The `aud` claim the assertion has to have. Required |
| `federation.authorizedParty` | string | The `azp` claim the assertion has to have. Required |
| `federation.clientID` | string | What the identity provider sends as `client_id`. You choose it. Required |
| `federation.tokenLifetime` | duration | How long a token of the gateway works, from `1h` to `6h`. Default: `1h` |

The tokens the federation hands out are kept in Redis as hashes, so every replica of the `admin` role accepts them.
The discovery documents (`ServiceProviderConfig`, `ResourceTypes`, `Schemas`) need a credential like everything else under the path.

## `upstreams`

A map from a name of your choice to a place where models run.

| Key | Type | For | Meaning |
|---|---|---|---|
| `type` | string | all | `anthropic`, `bedrock`, `foundry`, `oracle` or `vercel`. `mock` only with `development` |
| `baseURL` | string | all | Replaces the provider's public address |
| `apiKey` | reference | anthropic, vercel, oracle | A key of the provider |
| `region` | string | bedrock, oracle | The cloud region |
| `role` | string | bedrock | The AWS role to take on. Empty uses the developer's own login |
| `profileScope` | string | bedrock | Which inference profiles to use: `global`, `us`, `eu`, or empty for none |
| `resource` | string | foundry | Name of the Foundry resource |
| `subscription`, `resourceGroup` | string | foundry | Locate the resource in Azure, to list its deployments and to prove what it stores |
| `tenantID`, `clientID` | string | foundry, anthropic | The Entra app the gateway signs in with, or Anthropic's service account in `clientID`. Empty uses the developer's own login |
| `workspace` | string | anthropic | The workspace whose retention setting is the proof |
| `compartment`, `project` | string | oracle | OCIDs of the compartment and the Generative AI project |
| `signing` | object | oracle | The API signing key of a user, in place of `apiKey`: `tenancy`, `user`, `fingerprint` and `privateKey` (a reference to the PEM) |
| `residency` | string | all | Where the upstream processes data, such as `global`, `us` or `eu`. Data policies compare against it |
| `discount` | share | all | A negotiated rate for every model here. It lowers the rates from the lock file, and never a `price` written in this file |
| `failover` | string | all | `off` sends this upstream's errors straight to the client, without a retry and without ever pausing the upstream. Default: `on` |
| `betas` | string | all | Where the provider reads Anthropic's betas: `header` or `body`. Default: `body` for Bedrock's `runtime` endpoint, `header` otherwise. [What happens to them](api.md#betas) |
| `promptCache.inject` | boolean | all | Adds cache points to Messages requests that set none. Default: `false`. It changes the bytes of those requests, so [roll it out in two steps](api.md#cache-points) |
| `proofExpires` | date | all | When the provider's approval ends, such as `2027-06-30`. The gateway warns 90 days before |
| `firstByteTimeout` | duration | all | Longest wait for the response headers. Default: `failover.timeout`, and `10m` if that isn't set either |
| `idleTimeout` | duration | all | Longest silence within a response. Default: `2m` |
| `quota` | object | all | Turns on routing by quota, below |
| `dropParams` | list | all | Parameters the provider rejects, below |
| `models` | list | all | The models this upstream runs, below |

### `upstreams.<name>.quota`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `source` | string | empty | `auto` follows the provider's numbers. Empty turns routing by quota off |
| `newSessionsUntil` | share | `80%` | How full a pool may be for new sessions |
| `runningSessionsUntil` | share | `95%` | How full it may be before running sessions move away |
| `counting` | string | by type | How the provider counts: `bedrock` or `foundry` |

### `upstreams.<name>.dropParams[]`

| Key | Type | Meaning |
|---|---|---|
| `params` | list | Top-level request fields, or paths such as `reasoning.effort`. Required |
| `models` | list | Limits the rule to these patterns |
| `clients` | list | Limits the rule to these programs, such as `codex` |

Each dropped parameter is named on the trace and in the usage event, without its value.

### `upstreams.<name>.models[]`

Every model has to be listed at an upstream of its route.
Most entries are one line, because `aigw config resolve` writes the rest to the lock file.

| Key | Type | Meaning |
|---|---|---|
| `model` | string | The name clients use, from `models` |
| `id` | string | The string the provider receives: a model ID, an inference profile, a deployment name. Default: looked up, else the same as `model` |
| `endpoint` | string | Forces `runtime` or `mantle` on Bedrock |
| `formats` | list | The API formats the model has here: `messages`, `responses`, `chat`, `systemone`. Empty uses what is known about the provider |
| `reasoningBoundary` | string | Upstreams that share a name here can read each other's encrypted reasoning. Set it only after you have tested that |
| `price` | object or `free` | `input`, `output`, `cacheRead`, `cacheWrite`, `cacheWrite1h`, and `tiers` with `aboveInputTokens` and the same rates. Missing rates come from the lock file |
| `quota.tokensPerMinute` | number | Size of the quota pool. Overrides the provider's value |
| `quota.outputWeight` | number | How many tokens of quota one token of output uses |
| `limits.contextWindow`, `limits.maxOutput` | number | Override the provider's values |
| `capabilities.webSearch` | boolean | Whether the provider runs the web search tool itself |
| `capabilities.vision`, `capabilities.pdf`, `capabilities.tools` | boolean | Whether the model takes images, PDF files and tools. They only change what the model lists say. Default: what `aigw config resolve` found at the providers and wrote into the lock file, and nothing for a model no provider describes |
| `promptCache.inject` | boolean | The same as on the upstream, for this model. It wins over the upstream's |
| `capabilities.reasoning` | boolean | Whether the model takes a reasoning effort. With `false` the gateway leaves `reasoning`, `reasoning_effort`, `thinking` and `output_config.effort` out of requests to it and lists them in the usage event as `dropped`. Empty uses what `aigw config resolve` found at the providers. A model no provider describes gets the effort as it came, and the provider answers |

## `routes`

A list; the first entry that matches a model and a person wins.
A route uses only the upstreams it names, so an EU route never falls back to a global one.

| Key | Type | Meaning |
|---|---|---|
| `models` | list | Patterns of model names. Required |
| `groups` | list | Limits the route to people in one of these groups |
| `upstreams` | list | In order of preference. Required |

## `failover`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `retries.rateLimit`, `.serverError`, `.timeout`, `.auth` | number | `1`, `1`, `0`, `0` | Extra attempts at the same upstream, by kind of error |
| `openAfter.rateLimit`, `.serverError`, `.timeout`, `.auth` | number | `5`, `3`, `2`, `1` | Errors in a row that take an upstream out |
| `openFor` | duration | `2m` | How long it stays out |
| `timeout` | duration | none | How long to wait for the first byte of an upstream that sets no `firstByteTimeout` of its own |
| `encryptedAgentMessages` | boolean | `false` | Keeps the messages between Codex's agents encrypted for models other than GPT, whose messages always are. A session can then only move to another provider with a gap in its history |

## `webSearch`

Runs the web searches of Claude Code and Codex [where the upstream has no web search](../understanding/web-search.md).

| Key | Type | Default | Meaning |
|---|---|---|---|
| `provider` | string | empty | `agentcore`, or empty for none. `mock` only with `development` |
| `gateway` | string | empty | Address of the AgentCore gateway |
| `region` | string | empty | Its AWS region |
| `role` | string | empty | The AWS role to take on |
| `pricePerThousand` | number | `7` | US dollars per thousand searches, charged to the user |
| `maxUses` | number | `8` | Most searches in one request |
| `retention` | string | `any` | What the search service keeps. With `any`, search is off for requests that need `none` |

## `mcp`

Puts MCP servers behind the gateway's sign-in, as described in [the guide](../guides/mcp-servers.md).
A client reaches the server with the key `docs` at `<gateway>/mcp/docs`.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `callsPerMinute` | int | `0` | How many tools of one server one person may call within a minute, for servers that don't say. 0 is no limit. See [Limit how often tools are called](../guides/mcp-servers.md#limit-how-often-tools-are-called) |
| `keepCalls` | duration | `2160h` | How long the gateway keeps [the record of a tool call](../guides/mcp-servers.md#see-what-was-called), 90 days by default. A worker deletes older ones. `0` keeps them for good, and a negative duration is refused when the gateway starts |
| `servers.<key>.url` | string | none | The server's MCP address. `https`, or `http` with `private: true` or `development` |
| `servers.<key>.transport` | string | `http` | `http` for Streamable HTTP of any revision. `sse` for [the transport before it](../guides/mcp-servers.md#servers-of-the-older-transport), where `url` is the address of the stream. There is no `stdio`: the gateway starts no programs |
| `servers.<key>.title` | string | empty | What people see in place of the key |
| `servers.<key>.description` | string | empty | One sentence on what the server is for |
| `servers.<key>.auth` | string | `none` | How the gateway signs in: `none`, `service` for one credential that everyone shares, `user` for [every person's own sign-in](../guides/mcp-servers.md#let-people-sign-in-as-themselves), and `signed` or `exchange` to [tell a server who calls](../guides/mcp-servers.md#tell-a-server-who-calls) |
| `servers.<key>.signed.audience` | string | the `url` | For `signed`: the audience of the token the gateway signs |
| `servers.<key>.signed.groups` | bool | `false` | For `signed`: adds the person's groups to the token, at most 200 |
| `servers.<key>.exchange.tokenUrl` | string | none | For `exchange`: the token endpoint of the authorization server. `https`, or `http` with `development` |
| `servers.<key>.exchange.flow` | string | `token-exchange` | `token-exchange` for RFC 8693, or `on-behalf-of` for Microsoft Entra ID |
| `servers.<key>.exchange.clientId` | string | empty | The client the gateway is at the authorization server. `on-behalf-of` needs it |
| `servers.<key>.exchange.clientAssertion` | string | empty | A reference to a token that proves the gateway is that client, such as `gcp-id://api://AzureADTokenExchange` |
| `servers.<key>.exchange.clientSecret` | string | empty | A reference to the client's secret, in place of `clientAssertion` |
| `servers.<key>.exchange.scope` | string | empty | What the new token is for. `on-behalf-of` needs it |
| `servers.<key>.exchange.audience`, `resource` | string | empty | The server the token is for, in a token exchange. One of scope, audience and resource has to be set |
| `servers.<key>.tools` | string | `pinned` | `pinned` gives people [the tools an administrator approved](../guides/mcp-servers.md#approve-its-tools), as they were approved, and needs `store.postgres`. `open` passes on whatever the server lists |
| `servers.<key>.credential` | string | empty | A [reference](#rules-for-the-whole-file) to the secret for `service` |
| `servers.<key>.header` | string | `Authorization` | The header the credential goes into. `Authorization` gets it as a bearer token, any other as it is |
| `servers.<key>.oauth.clientId` | string | empty | For `user`: a client you registered at the server's authorization server, with the redirect address `<dashboard>/auth/mcp/callback`. Without it the gateway registers itself |
| `servers.<key>.oauth.clientSecret` | string | empty | A reference to that client's secret. Empty for a public client |
| `servers.<key>.oauth.scopes` | list | empty | The permissions to ask for. Empty asks for what the server names |
| `servers.<key>.oauth.metadataUrl` | string | empty | The authorization server's metadata document, for a server that doesn't say where it is. `https` |
| `servers.<key>.oauth.resource` | string | the server's address | What the gateway names as the resource of the token. `none` leaves it out, which Entra ID needs |
| `servers.<key>.listed` | string | empty | `public` shows the server in [the registry](../guides/mcp-servers.md#clients-that-read-a-registry) to callers who are not signed in. Needs `registry.anonymous` |
| `registry.anonymous` | bool | `false` | Answers callers of the registry who are not signed in, with the servers that have `listed: public`. GitHub Copilot needs it |
| `clients.signIn` | bool | `false` | Lets [programs sign in by themselves](../guides/mcp-servers.md#programs-that-sign-in-by-themselves) with OAuth, with the gateway as the authorization server of its own MCP addresses. Needs `store.postgres` and at least one server |
| `clients.keep` | duration | `720h` with `scim`, else `12h` | How long a person's yes lasts before a program has to ask again |
| `clients.documents` | bool | `true` | Takes a program that names itself by the `https` address of a document about itself. The gateway fetches that address with [the checks of an MCP server's address](../guides/mcp-servers.md#add-a-server) and follows no redirect |
| `clients.known[]` | list | empty | Programs you entered: `id`, `name` and `redirects`, the addresses a browser may be sent back to. The port of an address on the person's own computer doesn't count |
| `clients.registration.enabled` | bool | `false` | Lets a program register itself, which Gemini CLI needs. Such a program picks its own name, and the page that asks the person says so |
| `clients.registration.redirects` | list | empty | Addresses besides `localhost` and `127.0.0.1` that such a program may register, each matched letter for letter |
| `vault.active` | string | empty | ID of the key that seals new sign-ins. Needed as soon as one server has `auth: user` |
| `vault.keys[]` | list | empty | Keys as in [`sealing`](#sealing): `id`, `secret` and `kmsKey`. The `serve` and the `admin` role read them. Use other keys than `sealing` has |
| `servers.<key>.private` | boolean | `false` | Allows an address inside a private network. Without it the gateway refuses private, loopback and link-local addresses |
| `servers.<key>.timeout` | duration | `5m` | The longest one call may take |
| `servers.<key>.callsPerMinute` | int | `mcp.callsPerMinute` | The same limit for this server. 0 takes the limit off |
| `groups` | map | empty | Names for lists of patterns over the keys |
| `access.restricted` | list | empty | Groups that only a grant by name opens |
| `access.default` | list | empty | Groups of people that no grant matches |
| `access.grants[].group`, `.user` | string | none | Whom the grant is for, as in `modelAccess` |
| `access.grants[].servers` | list | none | Names of groups. Grants add up |

A key has 1 to 16 characters of `a-z`, `0-9` and `-`.
Clients put it in front of every tool name, and Cursor allows 60 characters for both.

Without `groups`, everyone who can sign in may use every server.

## `dataPolicies`

A list of rules about where data may go.
Every rule that matches applies, and the strictest wins.

| Key | Type | Meaning |
|---|---|---|
| `models` | list | Patterns. Empty means every model |
| `groups` | list | Limits the rule to people in one of these groups |
| `retention` | string | The most a provider may keep: `none`, `efs` or `any` |
| `residency` | string | Where data has to stay. Only upstreams with the same `residency` qualify |
| `allow` | list | Request fields and tool types you have checked to work with zero data retention, in addition to the ones the gateway knows. Patterns such as `web_search_*` work |

A rule needs `retention` or `residency`.
No upstream qualifies for `efs` yet, so such a rule refuses every request it matches.

## `modelGroups` and `modelAccess`

`modelGroups` maps a name to a list of patterns.

| Key | Type | Meaning |
|---|---|---|
| `modelAccess.restricted` | list | Model groups that only a grant by name opens, whatever else matches |
| `modelAccess.default` | list | Model groups of people that no grant matches |
| `modelAccess.grants[].group` | string | A group from the token, or a SCIM group by its display name or its ID at the identity provider |
| `modelAccess.grants[].user` | string | A user's ID or sign-in name, in place of a group. With several issuers write the whole ID, such as `entra:<object ID>`: anything else means the user of every issuer with this ID or name, and `aigw config validate` warns about it |
| `modelAccess.grants[].models` | list | Names of model groups. Grants add up |

## `budgets`

A list.
Every budget that matches a request has to have room; [How budgets are counted](../understanding/budgets.md) has the details.

| Key | Type | Meaning |
|---|---|---|
| `name` | string | Appears in errors, headers, reports and the limits file |
| `models` | string | One model group. Empty counts every model |
| `window.type` | string | `fixed` follows the calendar, `session` opens with the user's first request |
| `window.every` | string | `hour`, `day`, `week` or `month`, for fixed windows |
| `window.start` | string | The weekday a week starts on |
| `window.timezone` | string | An IANA name, such as `Europe/Berlin` |
| `window.duration` | duration | Length of a session window |
| `default` | amount | Limit of everyone without another one: dollars, or `unlimited`. Without it, the budget applies only to the users and groups it lists |
| `limits[]` | list | `{ group, limit }` or `{ user, limit }` |

`userLimits` is a path or `gs://bucket/object` of a CSV file with the columns `user,budget,limit`.
A row means the same as a `user` entry under `limits`, and the same user and budget in both places is an error.
A `user` in either place is an ID or a sign-in name, with the same advice for several issuers as in [`modelAccess.grants[].user`](#modelgroups-and-modelaccess).

## `spendAlerts`

Watch the total of everyone together.
They raise the metric `aigw_spend_alert` and refuse nobody.

| Key | Type | Meaning |
|---|---|---|
| `every` | string | `day`, `week` or `month` |
| `warnAt`, `alertAt` | number | US dollars |

## `secrets`, `telemetry` and `policies`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `secrets.mode` | string | `flag` | `off` doesn't search prompts for secrets, `flag` reports them and changes nothing, `enforce` does what the policy decides |
| `secrets.disable` | list | empty | Detectors that stay off |
| `telemetry.content` | string | `none` | What traces may contain: `none`, `redacted` or `full`. See [What is logged](../understanding/data.md) |
| `policies` | string | empty | A directory or zip file of Sigil policies, or `gs://bucket/object.zip` |

The policies lie in one directory per kind.
A directory that is missing means the default of its kind.

| Directory | Policy | Kind | Decides | Default |
|---|---|---|---|---|
| `request` | `gateway.request` | `GatewayRequest@1` | Whether a request goes ahead: `deny`, `flag` or `allow` | `allow` |
| `secrets` | `gateway.secrets` | `SecretFinding@1` | What happens to a secret in a prompt: `block`, `allow`, `flag` or `redact` | `flag` |
| `tool` | `gateway.tool` | `GatewayTool@1` | Whether a person sees and calls a tool of an MCP server: `deny`, `flag` or `allow` | `allow` |

The repository's `policies` directory holds a default for each kind, with examples, and `policies/kinds` holds the inputs, decisions and reasons of each kind as a file.
[Write rules for tools](../guides/mcp-servers.md#write-rules-for-tools) describes the third kind.
A request policy also sees which MCP servers a client has that don't go through the gateway, see [Find servers that go around the gateway](../guides/mcp-servers.md#find-servers-that-go-around-the-gateway).

## `aliases`, `models` and `clients`

`aliases` maps a name clients may send to the name of a model, such as `claude-opus-5: claude-opus-5-5`.
Access, budgets and data policies see the model behind it.

An alias can also be an object with `model`, `displayName` and `metadata`.
With a `displayName` or `metadata` it appears in `/v1/models`, `/model/info` and the model hub, marked as an alias of its model, for the people who may use that model.
An alias in the short form works and isn't listed.

```yaml
aliases:
  claude-opus-5: claude-opus-5-5
  opus:
    model: claude-opus-5-5
    displayName: Opus (latest)
    metadata: { tier: large }
```

Only models under `models` exist.

| Key | Type | Meaning |
|---|---|---|
| `models[].name` | string | What clients send, in lower case |
| `models[].displayName` | string | What people see |
| `models[].description` | string | One sentence about what the model is good for, shown in the model hub and in the pickers |
| `models[].vendor` | string | Who made it. Empty guesses from the name |
| `models[].defaultMaxOutput` | number | Used when a translated request has no limit and the provider requires one |
| `models[].auto` | object | Makes this a name that picks a real model once per session: `default`, and `rules` with `model`, `maxPromptBytes`, `tools` and `effort`. The first rule that fits wins |
| `models[].metadata` | map | Any keys, returned by the model lists for tools that read them. The gateway reads `priority`, `defaultFor` and `codex` when it builds the list for Codex |
| `clients.gateway` | string | The address the gateway tells programs to use. Empty uses `server.publicURL` |
| `clients.codex.catalog` | string | Path of the `models.json` of the Codex release you support, from `codex debug models --bundled` |

## `shadow`

| Key | Type | Meaning |
|---|---|---|
| `senders` | list | User IDs of the gateways that may send copies of requests here, as `issuer:user` |
| `candidates` | map | From a tag to the address copies go to. `aigw shadow start --tag` names one |
| `credential` | reference | The token that proves where a copy comes from. Without one, it is the identity token of the Google service account |
