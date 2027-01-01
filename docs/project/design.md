---
title: Design decisions
icon: mdi:drawing
---

This page is a design record: it was written before and while the gateway was built, and it keeps the decisions and their reasons as they were taken.
What was built is described in [Design goals](../understanding/design-goals.md), [The parts and what each one does](../understanding/architecture.md) and [How a request travels](../understanding/request-path.md), and the exact keys and commands are in [Configuration](../reference/configuration.md) and [Commands](../reference/commands.md).
Where this record and those pages differ, those pages describe the gateway as it is.

This is the engineering record of the gateway: its architecture, the decisions behind it and the reasons for each.
Read it if you want to know why the gateway works the way it does, or before you change it.
To use the gateway, start with the [quickstart](../getting-started/quickstart.md).
[Compatibility](../reference/compatibility.md) says what it works with, and the [roadmap](/project/roadmap.html) what comes next.

Decisions are marked D1 to D26 and listed under [Decisions](#decisions). Facts I could not confirm are marked S1 to S16 and listed under [Open facts](#open-facts), each with the test that settles it.

## Architecture

One Go binary, `aigw`, and one container image, run in separate roles. Each role scales and fails on its own.

| Role | Does | Scales on | May use |
|---|---|---|---|
| `aigw serve` | Inference only | open streams and CPU | Redis, providers. No Postgres login at all |
| `aigw admin` | Web UI, usage API, blocking users, grants | requests, 2 replicas | Postgres, Redis |
| `aigw worker` | Writes usage to Postgres, refreshes prices and ZDR proofs, cleans up after dead replicas | 2 or more replicas, all active | Postgres, Redis, provider APIs |
| `aigw migrate` | Schema migrations before a rollout | per deploy | Postgres |

Keeping the UI out of `serve` means that a heavy usage query can't slow down inference (D25).

`aigw all` runs `serve`, `worker` and `admin` in one process on one address, for a small installation and for a trial: it trades the separation above for one service to run, and it is the only place where `serve` code shares a process with a Postgres login.
`deploy/terraform/modules/small` builds on it: one Cloud Run service with its own network, Valkey and Cloud SQL beside a gateway that already runs, which shares nothing with it except the service account that signs in to the providers.

```mermaid
flowchart LR
  C[Claude Code, Codex, CI] --> LB[Load balancer]
  LB --> S1[serve] & S2[serve] & S3[serve]
  S1 & S2 & S3 --> P[Bedrock, Foundry, Anthropic, Vercel]
  S1 & S2 & S3 <--> R[(Redis)]
  R --> W1[worker] & W2[worker]
  W1 & W2 --> PG[(Postgres)]
  W1 & W2 -- snapshot: prices, proofs, limits --> R
  U[Browser, usage API clients] --> A[admin]
  A --> PG & R
```

### Request path

```text
 1  verify JWT                          in memory
 2  resolve the model name              in memory, auto choice comes from the session record
 3  collect every model the request names, such as advisors and fallbacks
 4  request policy (Sigil)              in memory
 5  model access, for every model       in memory
 6  drop upstreams that break a retention or residency rule, for every model
 7  start script                        Redis, one round trip
      blocked? budget left? concurrency free?
      picks the upstream: session first, then order and free quota
      records the request as in flight and reserves its quota
 8  secret scan and policy              in memory, only blocks not seen before
 9  forward, translating only if formats differ
10  stream back
11  settle script                       Redis, one round trip, after the last byte
      charge, free the slot, write the usage event
```

### Web server: net/http instead of Gin (D24)

I benchmarked all three candidates as a streaming proxy on an M1 Max, with 400 KB requests, 150 requests per second and about 1,500 open streams:

| Server | Time to first byte, p50 | p99 | Routing alone |
|---|---|---|---|
| No gateway | 0.79 ms | 8.6 ms | |
| net/http | 1.03 ms | 8.9 ms | 90 ns |
| Gin | 1.09 ms | 12.0 ms | 35 ns |
| fasthttp | 1.12 ms | 10.7 ms | 2 ns |

One run on one laptop, so the p99 differences are noise. The result is clear enough: the server doesn't matter for latency. Gin isn't slow, and it runs on net/http anyway.

I recommend plain `net/http`. Its router handles methods and path parameters, which is all we need. It gives direct control over flushing, deadlines and cancellation of streams, and it has no wrapper around the response writer. fasthttp is out, because it lacks HTTP/2 and its README recommends net/http for most cases.

**The time goes into the request body.** For a 400 KB conversation:

| Step | Time |
|---|---|
| Read the top-level JSON fields | 0.6 ms |
| Hash the body | 0.2 ms |
| Secret scan with 8 ordinary regular expressions | **27 ms** |
| The same without the generic `password=...` pattern, searching for fixed prefixes such as `AKIA` first | 0.7 ms |

One broad pattern caused 26 of the 27 ms. Hence these rules:

- A detector needs a fixed prefix to search for. Generic patterns may only run on blocks not seen before, within a time limit.
- The request body is scanned once as JSON, without decoding everything.
- The body is released once the first byte has reached the client, because failover is no longer possible then. Open streams otherwise hold it for minutes. The benchmark used about 1.4 GB for 1,500 streams.
- A replica limits the total bytes it holds and refuses new requests with a 503 above that.
- Connections to providers are opened at startup and kept warm.

### When something fails

Replicas keep nothing that can't be lost. Everything a session needs is in Redis or sealed inside what the client sends back, so any replica can serve the next turn.

| What fails | What happens | Recovery |
|---|---|---|
| A `serve` replica crashes | Its open streams break, and clients retry on another replica. A stream can't move to another replica | New requests avoid it as soon as the health check fails. Its requests are settled after about 10 s |
| A `serve` replica shuts down | It reports not ready, takes no new requests and finishes its streams for as long as the platform allows | No errors if the platform waits |
| A `worker` crashes | Another worker takes over its unfinished events | About 10 s |
| All workers are down | Inference continues. Events wait in Redis. ZDR proofs expire after 10 minutes, which stops Fable | When one is back |
| Postgres is down | Inference continues. Events wait in Redis. The UI shows no usage | Caught up on return |
| Redis is down | See [Storage and events](#storage-and-events) | 5 minutes of grace |
| A provider fails | See [Failover and encrypted content](#failover-and-encrypted-content) | Before the first byte |

**How a dead replica is cleaned up.** Each replica renews a key in Redis every 3 seconds, and it expires after 10. The start script lists every request under its replica. When a replica's key is gone, a worker settles its requests with an estimate and frees their slots. If the replica was only cut off and reports the real cost later, the settle script corrects the charge.

I tested this with a throwaway prototype on Valkey 8.1. A killed replica with 50 open requests was settled after 10.2 s, with the right total and no slots left over. Repeated and late settlements didn't charge twice. A second worker took over a dead worker's events after 10.4 s.

### Scaling

- **Signal.** Open streams per replica, with CPU as a second signal. Requests per second says little, because one request can last minutes.
- **Starting values,** to be corrected by the load test: 2 CPUs and 4 GB per replica, scaling at 300 open streams, a hard limit at 600, at least 3 replicas. Losing one then breaks at most a few hundred streams, and the others can absorb its load.
- **Fast start.** A new replica loads one snapshot from Redis (prices, limits, proofs, blocked users), fetches its provider tokens and then reports ready. The target is under 2 seconds. It never waits for Postgres or a provider's model list.
- **Balancing per request.** The load balancer must spread HTTP/2 requests, not connections. Otherwise old replicas keep all the traffic after scaling out.
- **Scaling in** only removes a replica after its streams have ended, or after the longest wait the platform allows.
- **Workers** share the event stream. More replicas mean more throughput, with no leader to elect. Refresh jobs use a lock in Redis that expires after 15 seconds.

**Where it runs (D26).** The design needs a container platform that can scale on concurrency, check readiness and wait for streams. Cloud Run does the first two. Its documentation says that it can, in exceptional cases, stop an instance that still has requests, with 10 seconds' notice. Its worker pools don't scale by themselves. Kubernetes (GKE) allows a wait of an hour and can scale on any metric, but is more to operate. We decide this in M9 with test S6, and until then use nothing specific to either.

### Load estimate

Limits and the load test are sized for 5,000 users. Request volume is an assumption to correct with real numbers: 10 to 20 million requests a month. With office-hours peaks that is roughly 100 to 200 requests per second, and a few thousand open streams if a stream lasts about 20 seconds. Open streams drive the sizing, not request rate.

Targets, to be proven by load test: under 5 ms p50 and 15 ms p99 added before the first upstream byte is requested, for same-format traffic with warm caches. Streaming adds no buffering.

## Repository layout

The layout follows unifi-cli. Its three rules files are in `.claude/rules/`, adapted to this project, and are binding:

- `pkg/` holds **all the bricks**, grouped by domain and nested. About 90% of the code lives here.
- `internal/app` is the **instruction manual**. It wires the bricks together, one function per role, and is the only package in `internal/`.
- `cmd/` **builds the model**: cobra commands around that wiring.
- `api/` holds our own API definitions.

Dependencies point one way: `cmd/` to `internal/` to `pkg/` to `api/`. `depguard` enforces it.

```text
api/
  v1alpha1/                 usage, session, budget and model types of our own API
  schema/                   generated JSON schema of the config, OpenAPI document
cmd/
  aigw/
    commands/               root.go, then one package per command or subject
    internal/support/       output helpers for commands
    testing/                golden tests and the e2e suite
  aigw-mock/                fake providers for local work and tests
internal/
  app/                      wiring: serve.go, admin.go, worker.go, shared.go

pkg/
  protocol/                 wire formats of clients and providers
    anthropic/  responses/  chat/  systemone/
    sse/                    stream reader and writer
    scan/                   finds and edits JSON fields without decoding the body
  translate/                conversion between formats
    ir/                     the internal representation
    anthropic/  responses/  chat/
  provider/                 interface.go: call a provider
    anthropic/  bedrock/  foundry/  vercel/  oracle/
    providerotel/  mocks/
  credential/               interface.go: short-lived logins for providers
    google/  aws/  azure/  anthropic/  static/
    mocks/
  identity/                 who is calling
    jwt/                    token checks, roles, principals
    session/                web login
    client/                 client name, version, session ID from headers
  guard/                    what must hold before a call
    access/                 model access
    policy/                 Sigil kinds, loading, host functions
    retention/              ZDR levels, with proofs in retention/proof/<provider>
    residency/
    secret/                 detectors, placeholders, scan cache
  routing/                  where a call goes
    route/  affinity/  breaker/  quota/  auto/
  envelope/                 sealed encrypted content
    seal/                   envelope format
    keyring/                KMS and local keys, rotation
    convert/                what happens to foreign content
  gateway/                  the request path
    decide/                 decision as data
    execute/                calls, failover, streaming, settling
    endpoint/               HTTP handlers for the client formats
  metering/                 what a call costs and who pays
    catalog/                models and prices, sources in catalog/source/<provider>
    cost/  budget/
    usage/                  events and totals
  state/                    interface.go: Redis state, start and settle scripts
    redis/  stateotel/  mocks/
  store/                    interface.go: Postgres, for admin and worker only
    postgres/               queries, postgres/migrations
    mocks/
  snapshot/                 prices, proofs and limits that every replica loads
  websearch/                interface.go
    agentcore/  mocks/
  shadow/
    mirror/  replay/  report/
  adminapi/                 usage API, budgets, blocking, web UI files
  config/                   types, defaults, validation
    file/  gcs/             where the config comes from
    lock/  diff/
  telemetry/
    trace/  metric/
    content/                the only way content can reach telemetry
  lifecycle/                readiness, draining, replica lease
  mockprovider/             the bricks behind aigw-mock
  client/usage/             Go client for the usage API

web/                        Next.js and shadcn, with embed.go for the built files
policies/                   default Sigil policies and their tests
deploy/                     compose.yaml, Terraform
```

- **Interfaces sit next to what they abstract,** in `interface.go`, with implementations, the OpenTelemetry wrapper and the mock as sub-packages. Only domains with a real seam get one: `provider`, `credential`, `state`, `store` and `websearch`.
- **`pkg/gateway` is the top of `pkg/`.** It uses the other domains, and none of them imports it. `pkg/protocol` is the bottom and imports none of them.
- **Two more `depguard` rules** protect the request path: `pkg/gateway` and `pkg/routing` can't import `pkg/store`, and only `pkg/gateway/execute`, `pkg/provider` itself and the wiring can import a provider.
- **Differences from unifi-cli's rules:** `net/http` in place of the terminal UI rules, JSON logs through otelzap in place of a log file, and new rules for the request path, for content in logs and for money as integers.

The tooling comes from unifi-cli too: `.mise.toml` with exact pins and the same task names, golangci-lint with golint-sl, pre-commit, GoReleaser, release-please and the VuePress docs. M1 copies it.

## Configuration

Viper reads one YAML file, `AIGW_` environment variables override it, and everything unmarshals into typed structs. Unknown keys are an error. `aigw config validate` runs in CI. Secrets never appear as values, only as references such as `gcp-sm://project/name`.

The full example is [config.example.yaml](../config.example.yaml). It was written from a LiteLLM config of the size a company ends up with. A script compared the two for every model, for Codex and for other clients: same providers in the same order, same dropped parameters, same access for someone without a role. Two differences are deliberate. GPT-6.1 Sol prefers Bedrock and overflows to Azure. And the old name `claude-opus-5` gets the Codex fix that Opus 5.5 already has. [Move over from LiteLLM](../guides/deploy/migrate-from-litellm.md) lists what isn't equal yet.

| | LiteLLM | Here |
|---|---|---|
| Lines | Thousands, generated | about 350, written by hand |
| Deployments | One per model, provider and client quirk | 32 models and 8 upstreams, and one `match` block with their routes |
| Add GPT failover to a model | A second deployment with all its details, and it breaks on encrypted content | One more upstream in a route |
| Change a drop rule for Codex | A duplicate deployment per model | One `drop` rule |
| A typo in a key | Ignored | The gateway doesn't start |

The sections are `server`, `auth`, `upstreams`, `failover`, `budgets`, `spendAlerts`, `secrets`, `telemetry`, `policies` and `models`. They name what exists, and the decisions about it are Sigil policies, as [Design of pipelines](design-policies.md) describes. Three rules protect against surprises:

- **Only models listed under `models` exist.** Without this, a pattern such as `gpt-6*` would give people every new model on the day a provider releases it. Adding a model takes one line.
- **Lookups happen at deploy time.** `aigw config resolve` asks the providers once and writes the exact model string, price source and context window of every model to a lock file, which is reviewed and deployed with the config. The running gateway never discovers anything, so a new Azure deployment can't change traffic. Only price values are refreshed while it runs.
- **`aigw config diff`** shows what a change means in practice: which people gain or lose which models, and which models change provider.

### Model strings

Any upstream can list `models`, which maps the name clients use to the exact string the provider receives. On Bedrock that is a model ID, an inference profile ID or a profile ARN. On Foundry it is the deployment name. The gateway sends the string as written.

`aigw config resolve` uses the first of these that applies:

1. The `id` configured for that model.
2. On Bedrock, the profile that matches `profileScope`.
3. The model ID or deployment with the same name.

So a model needs an entry only when you want to choose its profile. `endpoint` forces `runtime` or `mantle` and is optional.

- Clients, routes, budgets and usage reports only see the `model` name, so changing a profile does not affect them. Usage events also record the string that was sent.
- Price follows the string, because regional and global profiles can cost differently. If the string doesn't reveal its price, as with a profile ARN or a custom deployment name, the gateway looks up the profile or deployment. An optional `price` on the entry overrides that, as shown below.
- A changed string counts as a new origin for encrypted content, unless both share a `reasoningBoundary`. Running sessions then go through the conversion in [Failover and encrypted content](#failover-and-encrypted-content) once. S1 tests whether that is needed for a profile change in the same region.
- AWS rejects application inference profiles on the runtime Responses API. `aigw config validate` reports that combination for GPT models, and `--online` also checks that every string exists in the account.
- Entries are a list because Viper treats dots in map keys as nesting, which would break names like `gpt-5.5`.

A change takes effect with a new revision, like the rest of the config, so it can run in shadow mode first ([Shadow mode and rollouts](#shadow-mode-and-rollouts)).

### Model details, and what we take from LiteLLM

LiteLLM puts each model's details in `model_info`, next to `litellm_params`. I read its source at v1.114.0 (commit 2236d9d, 2026-12-16).

**Worth keeping:**

- **Metadata is separate from request parameters.** `litellm_params` goes to the provider, `model_info` doesn't. Our entries hold gateway fields only, and nothing in them is ever forwarded.
- **`base_model`** says which real model hides behind an Azure deployment name. Our `model` field does that job, and it is required.
- **Overrides per deployment** win over the shared price list.
- **`encrypted_content_boundary`** marks deployments that can read each other's encrypted reasoning. We add it as `reasoningBoundary`. Without it, we assume they can't. Set it only after a test like S1 shows that it works.
- **Retirement dates and successors** are in its price list. Our catalog stores them too, and warns 60 days ahead about configured models.

**What we do differently:**

| LiteLLM | Problem | Here |
|---|---|---|
| `model_info` accepts any key | A misspelled price key is stored and has no effect | Unknown keys stop the start |
| One flat object for price, access, routing, pause flags and UI | Access and routing rules are repeated on every deployment | Details on the entry. Access, routes, budgets and retention each have their own section |
| Prices in dollars per token, such as `0.0000075` | Easy to be off by a factor of ten | Dollars per million tokens, as on the providers' price pages |
| 182 cost fields in the price list, 81 of them with `_above_` in the name | Hard to read and to check | Five prices plus a list of tiers |
| Pricing keys are valid in both `litellm_params` and `model_info` | Two places for one value | One place |
| Missing prices are allowed unless `block_requests_for_models_without_pricing` is on. Its docs describe cases billed at $0 | Spend that no budget sees | A model without a price is blocked |
| Both prices set to 0 skips every budget check | A typo removes the budget | Only `price: free` does that |
| Up to seven name lookups, then pattern rules for capabilities | You can't see which entry applied | Exact match on `id`, and a command that shows the source |
| The list has `eu.anthropic.claude-fable-5-2`, which AWS's model card doesn't offer | A price looks like availability | `validate --online` asks the provider |

Most models need no entry. A full one looks like this:

```yaml
    models:
      - model: gpt-5.6-sol             # real model, the name clients use
        id: sol-prod-datazone          # sent to the provider
        reasoningBoundary: azure-se    # optional
        price:                         # optional, US dollars per million tokens
          input: 4.40
          output: 22
          cacheRead: 0.44
          cacheWrite: 5.50
          tiers:
            - { aboveInputTokens: 272000, input: 8.80, output: 33, cacheRead: 0.88, cacheWrite: 11 }
        limits: { contextWindow: 1050000, maxOutput: 128000 }   # optional
        capabilities: { webSearch: false }                      # optional
```

The numbers are examples. `cacheWrite1h` is the fifth price, for Anthropic's one-hour cache.

- **Overrides are merged.** Fields you leave out come from the catalog. If a price the model needs is then still missing, validation fails. It never becomes 0.
- **Negotiated rates** rarely need single prices. `discount: 12%` on an upstream applies to all its models.
- **Short names** are arms of the models policy, for example `"fast" => serve(reason: short_name, as: "claude-sonnet-5-5")`. They are resolved first, so access, budgets, retention and the other policies all see the model that answers. Policies can also read the name the client sent.
- **Every value can be explained.** `aigw models explain` and the admin page show where each one came from:

```text
$ aigw models explain gpt-5.6-sol --upstream foundry-se
id              sol-prod-datazone   config
price.input     4.40                config, catalog says 4.00
price.output    22.00               config, catalog says 20.00
contextWindow   1050000             catalog (vercel, 2026-12-17)
retention       not proven          ContentLogging is still on
access          frontier            engineering, security
```

### Details that belong to a model, not an upstream

Display names and client hints are the same wherever a model runs. They go in a top-level `models` list, once per model:

```yaml
models:
  - name: claude-opus-5-5
    displayName: Claude Opus 5.5
    defaultMaxOutput: 64000            # used only when the client sends no limit
    metadata:                          # free-form, returned by the model API
      clients: [claude, codex, opencode]
      priority: 380
```

`metadata` is the one place where any key is allowed. It exists for tools that configure clients from the gateway's model list, and `GET /api/v1/models` returns it. The gateway itself reads three keys when it builds the model list for Codex: `priority` orders the list, `defaultFor: [codex]` puts a model first, and `codex` replaces fields of the entry.

The translation policy can `drop` parameters a provider rejects. A rule can depend on the upstream, the model and the client:

```sigil
when upstream == "bedrock" and (model.name like "gpt-5*" or model.name like "gpt-6*") {
  drop(reason: bedrock_rejects_it, params: ["tool_choice"])
}

when client.name == "codex" and (model.name like "claude-*" or model.name in ["glm-5.3", "minimax-m2.5"]) {
  drop(reason: one_tool_call_at_a_time, params: ["parallel_tool_calls"])
}
```

Each drop is recorded on the trace. This is the only way a meaningful parameter disappears without an error.

### Global and EU inference

**Residency is a rule, not a route.** A `require` rule can say `when "eu-only" in user.groups { require(reason: eu_contract, residency: "eu") }`. Then only upstreams marked `residency: eu` qualify for those people, for every model and for every call, including web search and summaries. A route alone can't guarantee this, because an earlier arm for Fable or GPT would win.

Global profiles are the default, as you asked. An EU profile or an EU Data Zone deployment is a separate upstream, and a route sends chosen models or groups to it. A route only uses the upstreams it lists, so an EU route never falls back to a global one.

- **Fable 5.2 has no EU option on Bedrock.** AWS lists `us.` and `global.` profiles only. GPT-6.2 Sol is the same. Opus 5.5 has an `eu.` profile. I checked these three model cards on 2026-12-17.
- **Anthropic's own API** offers `global` and `us` for inference, not EU.
- AWS warns against trusting the prefix of a profile ID. `aigw config validate --online` reads the profile's real destination regions and fails if an `eu` upstream can leave the EU. The `eu.` profile for Opus can also run in Zurich or London, if called from there.

## Formats and translation

| Endpoint | Format |
|---|---|
| `POST /v1/messages`, `/v1/messages/count_tokens` | Anthropic Messages |
| `POST /v1/responses`, `/v1/responses/compact` | OpenAI Responses |
| `POST /v1/alpha/search` | The web searches that Codex runs itself |
| `POST /v1/chat/completions` | Chat Completions |
| `POST /v1/systemone` | Decisions |
| `GET /v1/models` | Anthropic's and OpenAI's shape, chosen by request headers, and the catalog of Codex when the query has `client_version` |
| `GET /.well-known/ai-gateway` | Address and sign-in for programs, without a token. It names no model |

**Same format in and out.** The gateway forwards the original bytes and edits only the fields it must, such as the model name. It never decodes and re-encodes the body. New provider fields and beta headers then work without a release, and prompt cache prefixes stay identical. Claude Code's gateway documentation requires this: forward `anthropic-beta`, the system array and error bodies untouched.

**Different formats.** Three decoders and three encoders meet in one internal representation, which covers all six directions you listed. Each direction needs request, response and stream conversion. Codex with Claude comes first, then Claude Code with GPT. The directions that end in Chat Completions come last.

**Claude's reasoning must survive translation.** Codex always reaches Claude through translation, and Claude needs its signed thinking blocks back unchanged when a tool result follows. The gateway puts the original block into the sealed envelope of a Responses reasoning item and unpacks it on the next turn.

Some features have no equivalent on the other side. The rule is that a lost optimisation, such as a cache hint, is dropped and recorded on the trace. A lost meaning, such as an unsupported server tool, returns a 400 naming the feature. Nothing is dropped silently.

The router prefers an upstream that speaks the client's format. Translation is the fallback.

**Decisions (D6).** There are two wire formats in use. System One is `/v1/systemone`, with a `state` and named questions, and the gateway docs I read link it to TypeSafe. OpenAI's is `/v1/decisions`, with an `input` and a question list. Neither streams. Of your four providers, only Foundry showed documented support: `Microsoft-Decision-1` on System One and `gpt-6-luna` on OpenAI's format. I found no Bedrock Decisions page, and LiteLLM's docs contradict themselves on it. So v1 accepts `/v1/systemone` and routes to Foundry.

**Automatic prompt caching.** OpenAI clients don't set Anthropic's cache markers, so a translated Claude request would pay full price every turn. The gateway adds markers when it translates, with a 5 minute lifetime, as LiteLLM can. It leaves requests from native Anthropic clients alone.

**Auto models (D21).** LiteLLM can offer models that pick the real one by how hard the prompt looks, and the example config has two. Here an auto model is a list of real models and a rule. The choice is made once per session, because switching models loses the cache and the reasoning. Access, budgets and retention apply to the chosen model. The first version uses simple rules such as prompt length and tools, with no extra model call.
Removed before release 0.1: a choice by the first request alone never moves a session to a stronger model when it gets hard, and no auto model is better than a bad one.

## Providers

| Provider | Formats used upstream | Production credential |
|---|---|---|
| Anthropic | Messages | Google identity token exchanged for a short-lived token |
| Bedrock runtime | Messages, Responses, Chat | Google identity token to AWS STS role |
| Bedrock mantle | Messages, Responses, Chat | Same |
| Foundry | Messages for Claude, Responses, Chat | Google identity token to Entra federated credential |
| Vercel | Messages, Responses, Chat | API key in Secret Manager |

**Anthropic does not need an API key.** It supports federation from Google service accounts, and from any other issuer of signed identity tokens, such as a Kubernetes cluster or a SPIFFE trust domain. I recommend that, with a key as a config option (D2).

**Short-lived tokens need care.** LiteLLM mixes up Azure tokens for GPT and for Claude, because its cache ignores the scope, and its cached clients keep tokens past their expiry. The same rules apply here to every provider:

- The cache key contains the identity, tenant, audience and scope. GPT and Claude on Foundry get separate tokens.
- Clients never hold a token. They ask for the current one on every request.
- Tokens are refreshed in the background 5 minutes before they expire. Many requests at once cause one refresh.
- A 401 triggers one refresh and one retry. If it still fails, the upstream counts as failing and the next one is tried.

**Vercel is the one static secret left.** Its docs describe API keys and Vercel-issued OIDC only. Nothing covers federation from outside Vercel.

**Bedrock needs both endpoints.** Fable 5.2 is listed on runtime only, GPT-5.5 on mantle only. Cross-region profiles exist only on runtime. AWS currently recommends runtime for new applications, so the adapter prefers runtime and uses mantle where needed. [Configuration](#configuration) shows how to choose the endpoint and profile per model.

**Converse isn't needed (D1).** LiteLLM calls open-weight models on Bedrock through Converse. AWS's model cards list Chat Completions on the runtime endpoint for all four open-weight models of the example config, so the gateway uses that. Converse is out of the plan unless a model appears that offers nothing else.

**Oracle Cloud (D20).** The example config runs Grok there first, with Foundry as backup, and one Qwen model on a dedicated endpoint, which shows a second cloud for one model family and a dedicated AI cluster that hosts a model. It comes last. Until then, Foundry serves Grok. Oracle signs requests with a static key today; S13 checks whether a Google service account can replace it. A dedicated endpoint has no token price, so it needs `price: free` or an hourly cost.

### Zero data retention

**Fable 5.2 doesn't come with ZDR.** It is one of Anthropic's "Covered Models", which require 30 days of retention unless Anthropic or AWS approved you for an exception. Where Fable can run:

| Upstream | Fable 5.2 with ZDR | Without approval |
|---|---|---|
| Bedrock | Yes, if AWS approved the account. AWS says eligible customers keep it for internal use "through at least June 30, 2027" | Mode `none` returns an error. **Mode `aws_review` answers normally and stores the data for up to 30 days** |
| Anthropic API | Yes, with an exception to Legacy ZDR | A Legacy ZDR workspace returns 400. **A standard workspace answers normally and stores the data for 30 days** |
| Foundry | Only if Anthropic authorised the Azure subscription. I found no way to check it by API | Depends on the subscription |
| Vercel | Never | Returns 400 if the request asks for ZDR. **Answers normally if it doesn't** |

The bold cases are the silent failure you described. Nothing in the answer reveals it, so the gateway has to rule it out before it sends the prompt.

Fable runs with retention mode `none`, so that is the setup the gateway has to preserve and enforce.

**EFS is not ZDR.** With Enterprise Frontier Safeguards, prompts and responses are kept for 30 days in a bucket you own. The gateway supports it as a separate level, and it never satisfies `none`:

| `retention` | Accepts |
|---|---|
| `none` | Only upstreams where nobody stores prompts |
| `efs` | Also upstreams with proven EFS |
| `any` | Everything |

**An upstream counts as ZDR only with proof.** The worker asks each provider every minute and publishes the result:

| Upstream | Proof |
|---|---|
| Bedrock, all models | Account or project mode is `none`, read separately for the region and for each endpoint. Bedrock's own invocation logging is off |
| Bedrock, GPT | The `openai-zdr` program also shows `enabled` |
| Anthropic | The workspace API reports `safeguards_storage` as `none`. `external` fails this check, `internal` means Anthropic stores it |
| Foundry, GPT | Azure reports `ContentLogging: false` on the resource |
| Foundry, Claude | None available, so it never qualifies for `none` (D17) |
| Vercel | The gateway sets `zeroDataRetention: true` on each request, and Vercel refuses if no provider qualifies. Not possible for Fable |

EFS has its own proof, used only for `retention: efs`:

| Upstream | Proof of EFS |
|---|---|
| Bedrock | The storage setting for Anthropic models is `customer_managed`, with key and bucket both `active` |
| Anthropic | `safeguards_storage` is `external`, and human review is `disabled` |

EFS is built when someone needs it. Until then the config accepts `efs`, but no upstream qualifies. Three things matter then:

- **Never enrol the ZDR account.** AWS turns ZDR off for accounts or projects that join its EFS preview. EFS needs its own AWS account and its own upstream here. `aigw config validate` rejects one AWS account serving both levels.
- **No slide from ZDR to EFS.** A Fable request under `none` fails if ZDR is lost, even when a working EFS upstream exists. Using EFS takes a config change, for chosen models or groups.
- **Cases need an answer.** On Bedrock, flagged requests arrive as files in your bucket and need a reply within 7 days, or AWS may stop serving you. Usage events store the provider's request ID, so you can find the user behind a case. Handling the cases stays outside the gateway.

Rules in the gateway:

1. **No proof means no.** If the provider reports another mode, the upstream is out at once. If it doesn't answer, the last proof stays valid for at most 10 minutes. A long worker outage therefore stops Fable, which is the safe direction.
2. **One gate for every call.** The provider client can't be called without a retention check for that exact upstream and model. Retries, failover, compaction summaries, web search continuations and `full` shadow runs all pass through it.
3. **The real model counts.** The rule is matched against the client's model name and against the model behind the configured string, so a name that stands for the model can't get around it. The same goes for every other model the request names, such as an advisor or a fallback. Each needs access, budget and a permitted upstream of its own. A field that could name a model but that the gateway doesn't know is refused.
4. **No substitute.** If no upstream qualifies, the gateway sends nothing and never switches to another model. The client gets a 403, which it won't retry: "claude-fable-5-2 requires zero data retention, and no provider confirms it right now. Your prompt was not sent. claude-opus-5-5 is available."
5. **Features that store data are refused.** Examples are code execution, message threads and the newer `web_search` versions with dynamic filtering. The gateway keeps a list of eligible features, and unknown ones are refused. `store` is always `false`.
6. **The gateway doesn't store it either.** For these models `telemetry.content` is always `none`.

Each usage event records the retention level and the proof behind it, so you can show an auditor which calls ran under ZDR. An alert fires when an upstream loses its proof, and 90 days before a configured expiry date such as June 30, 2027.

**AWS is the second lock.** Fable runs in its own AWS account with mode `none`. If the approval lapses, AWS itself rejects the call, whatever the gateway believes. An organisation policy (SCP) forbids changing the mode. SCPs don't apply to the management account, so it must not be that one.

**What remains.** Between two checks, someone with admin rights could switch an Anthropic workspace to standard retention, and calls would be stored until the next check, normally within a minute and at most 10. Anthropic has no equivalent of the AWS lock for this that I found, so I recommend Bedrock alone for Fable (D18). Providers also keep exceptions for legal duties and, on AWS, for flagged child abuse material.

## Failover and encrypted content

**Encrypted reasoning does not move between Foundry and Bedrock.** I found no report of one provider decrypting another's content, and many reports of `400 invalid_encrypted_content`, including between two Azure regions. One Bedrock user quotes an error saying reasoning is scoped to the region that produced it. No gateway can make failover lossless. It can make it error-free for most traffic, in this way.

1. **Seal.** The gateway wraps every `encrypted_content` value it returns in its own envelope, encrypted with a Cloud KMS-backed key. The envelope records which upstream, region, model and `reasoningBoundary` produced it, the key's ID and the user it belongs to. Content from another user is refused. Clients already treat the field as opaque and send it back. The origin is then known without storing anything.
   **Key rotation.** A new key is first given to all replicas for reading, and used for writing one release later. Old keys stay readable for 90 days. Losing a key would lose compacted conversations for good.
2. **Stick.** A session stays on its upstream while that upstream is healthy. This also protects prompt caching, which matters at your spend.
3. **Convert on failover.** For each item the new upstream can't read:

| Item | On failover | Loss |
|---|---|---|
| Reasoning | Remove the encrypted part, keep the summary text if there is one | Model reasons again for that turn |
| Compaction | Replace with a portable summary | Some detail |
| Sub-agent message in `agent_message`, or in the arguments of the tool call that sent it | Try the origin first. If it is down or gone, replace the encrypted part with a short note that the message was lost | The agent has to ask for it again |

**Compaction is the hard one.** The item is the only copy of the earlier conversation, and dropping it loses the context and its tool declarations. The gateway therefore also writes a plain summary at every GPT compaction, even if only one upstream exists today, because a later change of provider or profile would otherwise strand the session. If the summary call fails, the compaction still goes through, marked as not portable, and the gateway tries again at the next one. It writes the summary and seals it inside the same envelope. The client carries it, so nothing is stored. The cost is one extra model call per compaction, charged to the user (D3).

**Sub-agent messages can avoid encryption altogether (D22).** Codex marks the `message` parameter of its sub-agent tools with `encrypted: true`. The provider then returns that argument encrypted, and Codex passes it on to the other agent as an `agent_message`. The ciphertext therefore ends up in two places: the parent's tool call and the receiver's history. I propose that the gateway removes the marker from the tool definition and sets `encrypted_function_args: []` on the returned call. Codex's source treats exactly that value as a plaintext message, and its own tests use it. **This doesn't work for GPT**, as the trial showed: GPT knows these tools and refuses any other definition (`reserved for use by this model`). The marker therefore stays for GPT and goes for every other model. Two effects to accept for those: the messages are readable in Codex's local history, and our secret redaction can see them too.

**GPT failover is a main reason to replace LiteLLM.** After a move between providers, each sub-agent failed on its first request, and the parent chat failed for good once it received a sub-agent message. LiteLLM looks for encrypted content only at the top level of an item and strips only reasoning. Its open fix ([#58090](https://github.com/BerriAI/litellm/pull/58090)) covers nested content and compaction. It doesn't mention encrypted tool call arguments, and it drops compaction items with nothing in their place.

The gateway guards against the whole class:

1. **By field, not by type.** It looks for `encrypted_content` in every item, at any depth, including item types it doesn't know. On responses it also seals the arguments named in `encrypted_function_args`. Codex removes that field before replaying the call, so the gateway recognises sealed values by their prefix wherever they appear.
2. **A check at the exit.** Right before sending, each encrypted value must come from the upstream that is about to receive it. Content without our envelope has an unknown origin and counts as foreign. If anything foreign is left, the gateway converts it by the table above. If it can't, the client gets a clear error and nothing is sent.
3. **A second chance.** If an upstream still refuses the content, the gateway converts everything encrypted by the table above and retries once. Providers word this error differently: Azure says `invalid_encrypted_content`, Bedrock said `invalid encrypted protected value`. S1 collects the variants. It raises an alert, because this means rule 2 missed something.
4. **No bouncing.** After a failover the session stays on the new upstream until that one fails. The client keeps the original items, so each item is judged again on every request by its own origin.

Sessions that began on LiteLLM carry its own wrapper (`litellm_enc:`) and item IDs (`encitem_`). After the switch the gateway treats them as foreign. Reasoning is dropped, but a compaction item can't be converted, because no plain summary exists for it. Those sessions have to be restarted.

Other rules:

- The thresholds in the example: an upstream is skipped for 2 minutes after 5 rate-limit errors, 3 server errors or 2 timeouts. One retry for rate limits and server errors, none for timeouts.
- A single failed request fails over alone. The session moves only when the upstream is being skipped, so one 429 doesn't cost everyone their cache.
- Failover happens only before the first byte reaches the client. After that the client gets a proper error event and retries.
- 429, 5xx, connect errors and first-byte timeouts trigger failover. Other 4xx errors do not, except the retry for refused encrypted content above.
- A circuit breaker per upstream and model stops sending traffic to a failing one.
- `store` is forced to `false`, and `previous_response_id` returns a clear 400. Stored responses exist at one provider only, and Bedrock keeps them for 30 days.
- Claude thinking blocks are passed through unchanged. Fable 5.2 blocks work only in the account that produced them or one linked to it, so Claude failover between Anthropic and Bedrock loses reasoning too (S3).
- Fable 5.2 returns a 400 when anything before a thinking block has changed, including the system prompt and tools. So everything the gateway rewrites must come out byte for byte the same on every turn. Where a change is unavoidable, the gateway sets Anthropic's `drop_block` option, which drops the affected reasoning instead of failing.

### Routing by quota

Some models have a large quota at one provider and a small one at the other. GPT-6.1 Sol is your example: Bedrock should take as much as its quota allows, and Azure only the rest. Waiting for a 429 is too late, so the gateway keeps its own count.

**Counting has to follow the provider's rules.** A plain sum of tokens is far off:

| | Bedrock runtime | Foundry |
|---|---|---|
| When a request starts | New input plus `max_tokens` is deducted | Nothing is reserved for output |
| When it ends | Corrected to input, cache writes and output **times a weight** | Actual tokens |
| Output weight | 10 for GPT-6.1 Sol and 6.2 Sol, differs per model | 1 |
| Cache reads | Free | To be tested (S16) |
| Tells us what is left | No header documented. The quota value comes from AWS Service Quotas | `x-ratelimit-remaining-tokens` on every response |

LiteLLM's optional limit check counts after the call and has no output weight. Where it is not enabled, the `tpm` values only act as routing weights.

**How it works**

1. Each quota is a pool in Redis: account, region and model or profile. All replicas, aliases and formats share it. It covers the last 60 seconds in small steps, so there is no jump at the full minute.
2. The start script picks the upstream and reserves the estimate in the same step. Two replicas can't both take the last free tokens.
3. The estimate uses the session record. Input that was there last turn should come from the cache, so only the new part counts.
4. The settle script replaces the estimate with the real count.

**New sessions move first.** Moving a running GPT session costs its cache and its reasoning. So there are two limits:

| Pool is filled to | New sessions | Running sessions |
|---|---|---|
| under 80% | Bedrock | stay |
| 80 to 95% | Azure | stay |
| over 95% | Azure | move, with the conversion above |

A session that started on Azure stays there. New ones go back to Bedrock as soon as it drops under 70%. If every upstream is full, the client gets a 429 with the time when tokens become free.

**When the count is wrong.** Other users of the same AWS account don't appear in it. If Bedrock returns a 429 although the pool looks free, the gateway lowers its idea of the limit for a few minutes, raises it again step by step, and reports the difference. The admin page shows each pool.

I simulated an hour with a 2 million token quota, a traffic peak in the middle and AWS's rules, at three levels of load:

| Strategy | Share served by Bedrock | Requests that hit a 429 | Running sessions moved, per 1,000 requests |
|---|---|---|---|
| Wait for the 429 | 8 to 39% | 3 to 4% | 25 to 29 |
| Count input plus output after the call | 4 to 9% | 0.1 to 1.5% | 22 to 32 |
| This design | **11 to 40%** | **0%** | **6 to 7** |

The traffic is invented and the estimates in it are exact, so real numbers will be worse. The order of the three is what counts. The plain count does badly because it treats cached input as used quota.

```yaml
upstreams:
  bedrock:
    quota: { source: auto, newSessionsUntil: 80%, runningSessionsUntil: 95% }
    models:
      - { model: gpt-6.1-sol, quota: { tokensPerMinute: 2000000 } }   # optional, overrides the value from AWS
```

```sigil
"gpt-6.1-sol" => route(reason: fill_bedrock_quota, via: [Step(upstream: "bedrock", until: 80), Step(upstream: "foundry-gpt")])
```

The output weight comes from the model cards and is kept in the lock file. `aigw config resolve` fails if it is missing for a model with a quota.

## Identity

**Inference.** Every request carries a JWT. The gateway checks signature, issuer, audience and expiry locally against cached keys, then looks up the user.

| Client | How it gets a token |
|---|---|
| Claude Code 2.1.347 or later | Built-in company sign-in, set by managed settings |
| Codex | Runs `aigw token`, which its provider config supports |
| Tools that only take a static key | `aigw token`, if they can run a command. Otherwise not supported |
| CI and services | Workload OIDC tokens from GitHub, Google or Entra |

`aigw login` signs in through the browser and keeps the refresh token in the OS keychain. `aigw token` prints a fresh access token.

Codex accepts only the Responses format, so Claude models in Codex always go through translation.

**Web UI.** Authorization code flow with PKCE, handled by the Go server, with an HttpOnly session cookie. The Entra app uses a federated credential instead of a client secret.

**Users.** A user record comes from the first valid request, from SCIM, or from both (D7, D23). The key is the Entra object ID in either case, so one person is one user. Name and email are only for display and are updated from each new token. One-person limits in the config can use the object ID or the sign-in name.

**Groups are Entra app roles, SCIM groups, or both (D23).** A request sees the union. For roles, the Entra app defines roles such as `engineering` or `security`, and your admins assign existing Entra groups to them. Entra writes the roles into the token. Model access, budgets, routes, retention rules and Sigil policies all read them from there. Wherever the config says `group`, it means such a role.

- **Why roles and not the `groups` claim.** Entra leaves groups out of the token for people in too many of them. Roles cover only this app.
- **Changes arrive with the next token.** Entra's access tokens last 60 to 90 minutes. `maxTokenAge` rejects older ones, whatever their expiry says.
- **Immediate removal.** An admin blocks the user in the UI or through the API. A Redis flag stops their next request, even with a valid token. Disabling the account in Entra stops new tokens.
- **Who gets in.** Turn on "Assignment required" for the app in Entra. Otherwise anyone in the tenant can sign in and gets the `default` models.
- **Set up in Entra.** Assign the groups that contain the people directly. Don't rely on nested groups.
- **Admin access** uses roles too: `admin` can block users, change budget grants and start shadow runs, `viewer` only reads.
- **What roles alone give up:** the gateway doesn't know people who never signed in. SCIM, below, fills that in.

### Users and groups from SCIM

Entra's provisioning service pushes users and groups to the gateway, so that a group in Entra gives access to models without a new app role and without a change to the app registration (D23, D27 to D30).
The facts about Entra below are from Microsoft's [SCIM tutorial](https://learn.microsoft.com/entra/identity/app-provisioning/use-scim-to-provision-users-and-groups), its page on [known deviations](https://learn.microsoft.com/entra/identity/app-provisioning/application-provisioning-config-problem-scim-compatibility) and [how provisioning works](https://learn.microsoft.com/entra/identity/app-provisioning/how-provisioning-works).
Nothing here was run against a real tenant yet.

**The server.** SCIM 2.0 under `/scim/v2/`: `Users`, `Groups`, `ServiceProviderConfig`, `ResourceTypes`, `Schemas`, and `oauth/token` for the federation in D27. The `admin` role and `aigw all` serve it. The load balancer needs one rule for the prefix `/scim/v2/` with GET, POST, PUT, PATCH and DELETE, with a policy of its own, because the calls come from Microsoft's networks and not from yours. Cloud Armor can't follow Microsoft's `AzureActiveDirectory` service tag, whose ranges change every week, so by default the rule is open to every address, refuses a call without a credential before it reaches the gateway and limits floods. `scim.allowed_cidrs` narrows it for whoever keeps the ranges current.

**What Entra sends, and what the server therefore accepts.**

- `op` as `Add`, `Replace` and `Remove`, or in lowercase with the `aadOptscim062020` flag. On-demand provisioning ignores the flag, so both forms arrive at the same server.
- `active` as the text `"False"` or as a boolean.
- Removing members as `path: "members"` with a list of values, which by the RFC alone would remove everyone, and as `members[value eq "…"]` with the flag. Only a remove without values and without a filter empties a group.
- A replace without a path whose keys are dotted, such as `"name.givenName"`.
- Unknown entries in `schemas`, explicit nulls, and `"$ref": null` in members.
- Filters with `eq` and `and` only: `userName`, `externalId`, `emails[type eq "work"].value`, `displayName`. A filter that matches nobody answers 200 with an empty list, because Entra quarantines an app that answers 404 there.
- A second create of the same user or group answers 409 with `uniqueness`. A group PATCH answers 204.

**One person, one user (D28).** A SCIM user and a token belong to the same person when the token's object ID equals the SCIM `externalId` or `userName`, and otherwise when the token's sign-in name equals the SCIM `userName` or work email, compared without case. Entra's usual mapping sends the user principal name as `userName`, which is the `preferred_username` of the token; an admin can map `objectId` to `externalId` instead, which is the stronger match and the one the guide recommends. A replica makes this match itself for every request, from the published directory, so the order of "token first" and "SCIM first" makes no difference. A name never matches two different object IDs. The link is stored in Postgres and published with the directory, and a replica looks at it first, so a person who is renamed stays the same person.

**Groups (D29).** A SCIM group has the Entra object ID as its stable ID (`externalId`) and its display name. A member gets both as groups, next to the roles of the token, so a rule can name a group by name or by ID and nothing in the rules' code changes. The lists that give a role in the gateway (`adminGroups`, `viewerGroups`, `contentReaders`) are the exception: there a SCIM group counts by its ID only, because whoever may rename a group in Entra must not make admins here. A rename takes access away from rules that use the old name, so a rename is in the audit log, and the config warnings of the admin API, which the admin UI shows, list rules whose group is neither a SCIM group nor a role anyone signed in with. `aigw config validate` works on the file alone and can't know the groups. Entra doesn't flatten nested groups: only direct members of an assigned group arrive.

**Active and deleted.** `active: false` refuses the person's next request on every replica within seconds, like a block, with the code `account_deactivated`. DELETE does the same and leaves a mark, so a token that is still valid doesn't create the person again; history and usage stay. Setting `active` back restores the person with their memberships. A new create with the same key after a DELETE restores the person under the ID they had, and Entra sends their memberships again.

**Who may sign in (D30).** `auth.users.create: signIn` is the default and keeps today's behavior. With `provisioned`, a valid token of a person SCIM didn't send is refused with 403 and `account_not_provisioned`. `auth.users.serviceAccounts` lists the IDs that are exempt: applications that sign in with client credentials, and CI. Issuers that SCIM doesn't cover are not affected.

**No Postgres on the request path.** The admin role writes SCIM changes to Postgres and publishes the directory, a document of about 750 kB for 5,000 users in 300 groups, to Redis within a second or two; the worker publishes it again after a Redis that lost its data. Replicas load it like the limits file. A replica that can't reach Redis keeps the last directory for the 5 minutes of D9 and then refuses requests like everything else.

**Size.** Entra's first cycle sends one request per user, group and membership change, and its documented expectation for gallery apps is 25 requests a second. 5,000 users and a few hundred groups are then some ten thousand requests in a few minutes. Each is one small transaction; the directory is published at most once a second, not once per request.

### Model access

The access policy decides which models a user may call. Its rules give models, by name or by a pattern, to the roles in the token. A rule can also name a single user or a workload such as `ci`.

- **Rules add up.** Someone in both sales and security gets the models of both. Nobody gets a model without a rule. To take a model away from a person, remove the role, narrow the condition of the rule, or write a rule of the request policy, which can always deny more.
- **A broad pattern leaves out what only some may get.** A broad pattern leaks: `gpt-6*` also matches GPT-6 Cyber. The rule that uses it names the exception in `except`, and another rule grants that model to the people who should have it. Changed on 2026-12-27, before release 0.1: this replaced `modelGroups` and `restrictedModelGroups` in the configuration, where a model of a restricted group was only available through a rule that named the group.
- **Every model in the request is checked.** Anthropic requests can name further models, as a fallback after a refusal or as an advisor. Those need access too, and so does the real model behind a configured string.
- **The model list is filtered.** `GET /v1/models` shows each user only what they may call, so model pickers don't offer the rest.
- **A refusal is a clear 403:** "Your account doesn't have access to claude-fable-5-2. You can use claude-sonnet-5-5." Refusals appear in the request log.
- **Changes to the rules** reload within about a minute, like every policy.

**A role nobody has** gives nothing, so a typo in a rule can't open a model. `aigw config validate` lists every role the config uses, to compare with the app's roles in Entra.

Access, budgets and retention are separate checks, and a request must pass all three. A rule that gives Fable doesn't help when the Fable budget is empty or ZDR can't be proven.

**Mythos and Daybreak also need approval from the provider.** A rule here only decides who may use what you already have.

| Models | Needs | ZDR on Bedrock |
|---|---|---|
| Mythos 5.2 | Verification by Anthropic, for example its Cyber Verification Program | AWS approves ZDR per account and model, so approval for Fable may not include Mythos |
| Daybreak Blue, and GPT-5.6 Cyber through Daybreak Red | Approval for the matching Daybreak programme | Supported through the OpenAI ZDR programme |
| GPT-6 Cyber | Not checked | Not available |

The example config requires `retention: none` for Mythos, so it stays blocked until AWS confirms ZDR for it. Daybreak runs without ZDR, as you decided, so it falls under `any`.

## Budgets

A budget is a limit, a window and a set of models, applied per user. Every budget that matches a request must have room, so a request for Fable can count against `session`, `weekly` and `fable-weekly` together.

- **Fixed windows** are hour, day, week or month, with a start and timezone.
- **Session windows** open on the user's first request and close after the configured duration.
- **Individual limits** are set in the config file, per budget, as shown in [Configuration](#configuration).
- **Temporary grants** are the one budget action in the admin UI: extra dollars for one user until the window ends, with a reason and an audit record (D8).

For each budget, the gateway uses the first limit that exists:

1. The user's own limit, whether it is higher or lower than their group's.
2. The highest limit among the user's groups.
3. `default`. Without one, the budget applies only to the users and groups it lists.

`unlimited` switches that budget off for someone, and `0` blocks the models it covers. To put one person on a different window, such as monthly, set them to `unlimited` in the weekly budget and list them in a monthly budget that has no default.

Config can name a user by sign-in name or by Entra object ID. Spend is stored under the object ID, so a changed name doesn't reset it. A limit written with the old name stops matching, though, so use object IDs for limits that matter. The admin page lists names in the config that no user has signed in with yet. A changed limit applies from the next request after the deploy and keeps the money already spent in that window.

### Limits for thousands of users

Individual limits can live in a separate CSV file, so thousands of users do not fill the main config. It has one row per user and budget:

```csv
user,budget,limit
user-a@example.com,weekly,5000
user-a@example.com,fable-weekly,2000
user-b@example.com,weekly,20
```

- A row means the same as a `user` entry under `limits`. Setting the same user and budget in both places is an error.
- The path is a Cloud Storage object in production and a local file in development. The gateway reads the object with its service account.
- The gateway checks for a new version every minute, so a changed limit needs no deploy.
- It validates the whole file before using it. If a row is invalid, the previous version stays active, and the gateway logs the row and raises an alert metric.
- The last valid version is kept in Postgres, so new instances can start when the object is missing or broken.

The file can sit in Git, with CI validating and uploading it, or another system can generate it.

The check is part of the start script. Cost is added after the call finishes, as you asked, so overspend is limited to what a user has in flight. `maxConcurrentPerUser` bounds that. A request is charged to the windows it started in.

`spendAlerts` watch the total of all users. A default of $100 a week for 1,000 people would allow about $430,000 a month, so the sum needs its own alarm.

A blocked request gets an error in the client's own format, such as: "Your Fable budget is used up ($40 of $40). It resets Monday 00:00. Sonnet is still available under your weekly budget." Headers show the remaining amount on every response.

[Storage and events](#storage-and-events) covers what happens when Redis is down (D9).

## Prices and model catalog

Providers return token counts, not cost. Vercel is the exception, through a separate asynchronous lookup. So cost is tokens multiplied by a price we fetch. I checked the price feeds on 2026-12-17.

| Source | Prices | Context window and capabilities |
|---|---|---|
| AWS price list | Claude and GPT models, up to GPT-6.3 Astra in us-east-1 | Not in the feed |
| Vercel `/v1/models`, no login needed | Yes, all 548 entries, including cache and tiered prices | Yes |
| Anthropic Models API | No | Yes |
| Azure retail prices | GPT yes, under abbreviated meter names. No Claude found | No |

The catalog uses the upstream's own price first. For Anthropic direct and Claude on Foundry it uses Vercel's published price as the reference. Config can override any price or apply a discount per upstream, which you need if you have negotiated rates. The worker refreshes hourly and stores every price with its validity period, so old usage keeps its old price.

A model with no known price is blocked, because it would bypass every budget. `price: free` in the config is the only exception.

Model names differ per provider: `claude-opus-5-5`, `us.anthropic.claude-opus-5-5...`, or whatever you called the Foundry deployment. Strings set under an upstream's `models` always win. For the rest, built-in rules normalise the names, and the catalog lists Foundry deployments through Azure's management API.

**Options that change the price.** Faster or priority tiers and paid provider tools cost extra. The gateway knows the fields that affect the price. It either has a price for the value or refuses it.

**Disconnects.** If a client leaves mid-stream, the final token count hasn't arrived, and hidden reasoning never shows up in the stream. The gateway keeps reading for up to 30 seconds to get the real numbers. After that it cancels the call and charges a careful estimate: all input, what was streamed, and an allowance for reasoning. The admin page shows users with many estimated requests.

## Storage and events

**No message broker (D4).** At a few hundred events per second, Redpanda or Kafka adds a system to run without solving a problem you have. Everything goes through two Redis scripts, one before and one after the upstream call:

- **Start** checks block, budget, concurrency and session, and records the request as in flight, with an estimate.
- **Settle** charges the cost, frees the slot and appends the usage event to a Redis Stream, all at once. It remembers what it charged for each request, so running it twice adds only the difference.

Workers copy events to Postgres in batches and then acknowledge them. Rows are unique by request ID, and the totals change in the same transaction, only by what really changed. The same transaction hands out the cursor numbers for the usage API, one worker after the other, so a poller can't skip a late event.

**If Redis is unreachable,** requests continue for 5 minutes, then stop (D9). During that time:

- Replicas use the last spend they saw for a user. Someone a replica doesn't know gets a small fixed allowance.
- Blocked users stay blocked, because the list is in each replica's snapshot.
- Finished requests are kept in memory and written to the log as well, without any content. They go through the settle script when Redis returns, so the spend counts. If the replica dies first, a worker command imports them from the log.

**If Redis comes back empty,** it must not hand out fresh budgets. A marker key says that the state is complete. If it is missing, the start script answers "rebuilding", and replicas behave as if Redis were down. A worker restores this window's spend, grants and blocks from Postgres and then sets the marker.

**If Postgres is down for long,** the event stream grows. Redis runs with `noeviction` and is sized for 24 hours of events. An alert fires when the oldest event is 5 minutes old. Unwritten events are never trimmed.

Redis runs without cluster mode, since the scripts touch a user's keys and the stream together. A few hundred requests per second fit easily on one node with a replica.

**Postgres** holds users, grants, sessions, usage events, hourly and daily totals, prices and the audit log. Usage events are partitioned by day, and old days are dropped as whole partitions. At 10 to 20 million rows a month, Postgres is enough. Retention is configurable. [The database](../understanding/database.md) has the layout, the measurements with 49 million events, and how the tables change between versions.

**What a request leaves behind, besides its usage event.**

- *Why it went where it went.* Every request that started keeps a trace next to its event: how the name became a model, what let the person use it, each provider of the route with the reason it was called or left out, each call with what followed, and what the gateway changed. It holds codes, names and numbers and nothing of the prompt, and `GET /api/v1/usage/events/{id}/decision` and `aigw usage explain` read it. [How a request travels](../reference/trace-codes.md) lists the codes.
- *Why it was refused.* A request the gateway refuses before it starts has no event, because it cost nothing. It leaves a short record under its request ID, for callers the gateway knows and for the first six refusals of a person a minute on each replica, kept for `store.keepRefusals`, 30 days by default.
- *What it carried, only if someone turns that on.* `store.content` is `none` by default (D5). With `redacted` or `full`, the request, the request as the provider got it and the answer are sealed with the sealing keys on the replica, travel through Redis, and stay in Postgres for `store.keepContent`, 72 hours by default. The worker has no key, the `admin` role opens content for an admin who is also in `auth.contentReaders`, each read is in the audit log, and a request under `retention: none` is never stored. [What is logged and what never is](../understanding/data.md#stored-content-is-a-setting) has the rules and the room it takes.

**Google services.** Cloud SQL with IAM login. Memorystore for Valkey in its "cluster mode disabled" form, because Google documents IAM login there and Valkey speaks the Redis protocol. `state.redis.password: gcp-iam://` signs in with a token of the service account for every new connection and replaces connections after 30 minutes; that sign-in has not met a real instance (P16). Both use private networking.

**Cloud Run limits to design around.** Requests end at 60 minutes. HTTP/1 request bodies are capped at 32 MiB, so the container speaks HTTP/2 without TLS (h2c). An instance takes at most 1,000 concurrent requests. Minimum instances stay above zero, CPU stays allocated, and scale-in must not cut open streams (S6).

## Policies, web search, telemetry

**Rules are written in Sigil.** Go collects the facts and carries out the decision. The policy decides. Two kinds cover v1:

| Kind | Evaluated | Decisions, strongest first | Default |
|---|---|---|---|
| `GatewayRequest` | Once per request | `deny` with a message, `flag` with a message, `allow` | `allow` |
| `SecretFinding` | Once per secret found | `block` with a message, `allow`, `flag`, `redact` | `flag` at first, later `redact` |

```sigil
policy gateway.request: GatewayRequest@1

let contractor = "contractors" in user.groups

when client.name == "claude-code" and older_than(client.version, "2.1.347") {
  deny(reason: client_too_old, message: "Run `claude update`. This gateway needs Claude Code 2.1.347 or later.")
}

when client.name in ["opencode", "cline"] {
  deny(reason: client_blocked, message: "This client isn't approved. Use Claude Code or Codex.")
}

when contractor and model.name like "claude-fable-*" {
  deny(reason: model_not_allowed, message: "Contractors can't use Fable. Try claude-sonnet-5-5.")
}
```

```sigil
policy gateway.secrets: SecretFinding@1

when finding.detector in ["private-key", "gcp-service-account"] {
  block(reason: high_risk, message: "Your prompt contains a private key. Remove it and rotate the key.")
}
```

I compiled and ran policies like these against Sigil 0.8.3. I also ported three LiteLLM guardrails (a blocked client, a minimum version of the setup tool, and the flag for unconfigured clients), and all eight test cases gave the expected decision. The fourth, which blocks API keys, isn't needed, because the gateway has none. The request policy took about 1 microsecond on an M1 Max.

- **Inputs** are user and groups, client name and version, model, request format, and headers without credentials. A policy never sees prompt text or a secret's value.
- **Messages** reach the user in their client's own error format. The usage event records the decision, reason, and the file and line of the rule.
- **`flag`** lets the request through and records what a `deny` would have said. Use it to try a rule on real traffic, then change one word to enforce it.
- **Client facts** are parsed in Go: name, version, entry point such as CLI or editor extension, and the tool that configured the client, with its version, from a request tag.
- **Versions** need a host function, `older_than`, because Sigil has no version type yet. A version it can't parse counts as older.
- **Errors block.** When an evaluation fails, Sigil returns the kind's default, which is `allow` for requests. The gateway checks the error first, rejects the request and raises an alert metric.
- **Loading.** The policies are one tree, uploaded as one zip file, so an update is never half read. They reload like the user limits, checked every minute. A tree is published only when every kind compiles, and until then every replica keeps the whole last version. The last valid version is kept in Postgres. The files lie in any layout, because the header of each names its kind.
- **Testing.** `aigw policy` embeds the Sigil CLI with our kinds and host functions, so `aigw policy check`, `test` and `eval` behave exactly like the server. CI runs them before uploading the zip.

These rules steer honest users. Anyone can fake a header. Claude Code also puts its version in the system prompt, which serves as a second source.

The windows of budgets, their defaults and the limits of single users stay in YAML and CSV, and the gateway counts the running totals itself. Who gets which limit, which model and which route is a policy, as [Design of pipelines](design-policies.md) describes (D13).

**Secret detection** runs in Go before anything leaves the gateway.

- **It starts in `flag` mode.** Redaction can damage files: an agent reads a `.env`, sees `[REDACTED:aws-key:7f3a]` and writes that back. We look at real findings first and then decide which detectors enforce.
- Each redacted secret becomes a stable placeholder, such as `[REDACTED:aws-key:7f3a]`. The same secret always gives the same placeholder, so prompt caching still works.
- Agents resend the whole conversation every turn. The gateway remembers which detectors matched in blocks it has already scanned, keyed by hash and detector version, and scans only new ones. The policy still runs each time, so a stricter policy takes effect at once. In a running Fable session that changes earlier text, so the gateway uses `drop_block` for it ([Failover and encrypted content](#failover-and-encrypted-content)). The session record notes which policy version it started with, so a looser policy applies to new sessions only.
- Signed thinking blocks and encrypted items are never modified, since that causes a 400.
- Model output is not scanned in v1.

**Web search on Bedrock.** When a request carries Anthropic's `web_search` tool and the upstream lacks it, the gateway gives the model an ordinary tool, runs the query on AgentCore and continues the model call. The client sees Anthropic's normal search blocks in the stream. Later turns convert those blocks back for Bedrock. AgentCore caps queries at 200 characters and returns text, URL, title and date. Anthropic's exact citation format can't be fully reproduced. LiteLLM's docs put the price at $7 per 1,000 queries, and we charge it to the user's budget. Codex and other Responses clients get the same, with the results in a sealed reasoning item, and so do models behind a translation. For models with `retention: none` it stays off until we know what AgentCore keeps (S12).

**Metrics and traces** leave through OTLP. Prometheus can also scrape `/metrics`. S14 checks that Datadog's LLM view accepts our traces.

**OpenTelemetry** uses the GenAI conventions: one trace per request, with spans for policies, routing, each upstream attempt and each search.

| `telemetry.content` | Traces contain |
|---|---|
| `none` (default) | Model, tokens, cost, latency, status. No prompts or responses |
| `redacted` | Content after secret redaction and removal of email addresses, phone numbers and names from the JWT |
| `full` | Everything |

With `none`, the code that handles content is not given to the exporter at all, and a test proves that marker strings never reach traces, logs or Postgres. The request log in the UI shows metadata only. Storing content there is a separate choice (D5).

## Usage API and web UI

**API**, described by OpenAPI, with the same JWT login:

- `GET /api/v1/usage/events` returns raw events with a cursor. The cursor follows ingestion order, so a poller never misses late events.
- `GET /api/v1/usage/summary` groups by user, group, model, upstream, client, session or day.
- `GET /api/v1/sessions` and `/sessions/{id}`
- `GET /api/v1/budgets/me`
- JSON or NDJSON. Users see their own data, admins and approved service identities see all.

**UI**, Next.js and shadcn, exported as static files and embedded in the Go binary (D10). No Node server in production.

- **Overview.** Each budget as a bar with its reset time, spend over time, spend by model.
- **Sessions.** One row per session with client, models, cost, duration and cache hit rate. Opening it shows a timeline of requests, with subagents nested where the client reports them.
- **Search.** Filters in the [filt-rs](https://github.com/SierraSoftworks/filters) language, such as `model contains "opus" && cost > 1 && error`, kept in the URL so a view can be shared.
- **Admin.** The same views for everyone, upstream health, the loaded config read-only, and grants.

Sessions come from client headers. Claude Code documents `x-claude-code-session-id` and agent IDs. I did not find Codex's header documented, so we record real traffic (S5). The fallback is a hash of the conversation's start. A session key always includes the user and, where known, the agent, so two people can't share one. If a sealed item names another upstream than the session record, the sealed item wins.

## Shadow mode and rollouts

A new version or config runs next to the live one, sees real requests and reports what it would have done differently. Users never receive its answers.

**Google can't do this for us.** Cloud Run has revisions without traffic, tags with their own URL, percentage splits and rollback. I found no mirroring in Cloud Run, and Google's load balancer does not support mirroring to Cloud Run backends. So the live gateway sends the copies itself.

### What the shadow does

The live gateway sends a sample of requests to the candidate's tagged URL. Each copy includes the facts the live version used, such as budget state, user record and session upstream, so both decide from the same input. When the provider's response arrives, the live gateway forwards those raw bytes as well.

| Mode | Calls providers | Checks |
|---|---|---|
| `replay` (default) | No. Uses the live response | Login, policies, secret findings, budgets, routing, the request we would send, translation, token counts, cost |
| `full` | Yes, up to a dollar cap you set | All of that, plus real provider connections |

`replay` exists because of cost. At $1M a month you spend about $1,400 in an average hour, and copying every call for real would spend that again.

If the candidate picks another upstream or builds a different provider request, the live response no longer fits. The shadow records the difference and stops there for that request. Changes to routes or model strings therefore need a short `full` run or the canary step.

### What protects production

- The shadow can't write live state. The same revision later serves real users, so its login can't be read-only. Instead, a shadow request gets a store that has no write methods, and a test proves it.
- Shadow copies are accepted only from the gateway's own service identity, which the app checks itself. Otherwise a user could send a forged copy with a full budget.
- User traffic is accepted only on the public host name. Old revisions with a tag would otherwise still apply old access rules. Tags are removed after a rollout.
- Copies go through a small bounded queue. If the shadow is slow or down, the gateway drops copies and counts them. Live requests never wait.
- The candidate is named by its tag, never by a free URL, so nobody can point traffic at an outside address.
- The user's JWT goes along so login is tested too. Cloud Run's own check between revisions uses the separate `X-Serverless-Authorization` header.
- Prompts are in the candidate's memory while it works, as in the live version. The comparison stores metadata and hashes only.
- Shadow mode ends by itself after the set time.

### The report

`aigw shadow report` and an admin page group the differences by type, with counts and example request IDs:

```text
revision aigw-00042 (tag: candidate), 60 min, replay, 10% sample
compared 41,200   identical 41,163   different 37   dropped 12

  policy    31  allow -> deny client_too_old    policies/request/main.sigil:5
  cost       6  gpt-5.6-sol, +4.1% average      price changed
  latency       p99 added time 11 ms -> 12 ms
```

The numbers are an illustration. Expected differences can be accepted by type. `aigw shadow report --fail-on-diff` exits with an error when others remain, so CI can stop the rollout.

### A rollout on Cloud Run

```text
1. migrate    schema changes that the old version can live with
2. deploy     new revision, no traffic, tag "candidate"
3. smoke      a few real requests to the tagged URL
4. shadow     aigw shadow start --tag candidate --sample 10% --for 1h
5. compare    aigw shadow report --fail-on-diff
6. canary     1%, 10%, 50%, 100%, stopping on errors or latency
7. rollback   send traffic back to the old revision, which stays deployed
```

Starting a shadow run does not need a deploy of the live version. The command stores it in Redis with an end time and writes an audit record. Cloud Run lets running requests finish when traffic moves.

### What this requires from the design

- **Config belongs to a revision.** Each revision gets the config object's exact Cloud Storage generation, for example `AIGW_CONFIG=gs://my-bucket/config.yaml#1765990000`. Changing config means a new revision, and rolling back restores the old config too.
- **Policies and user limits reload live**, so they would skip this process. For them the live version can load a candidate file beside the active one, evaluate both and report the differences. Policies cost microseconds, so this covers every request and needs no second revision. `aigw shadow start --policies <file>` starts it.
- **Old and new versions run at the same time.** Database changes, Redis data, usage events and sealed content must work for both. A format change takes two releases: first read both formats, then write the new one. Otherwise a rollback breaks running sessions.
- **Changes to rewriting come in two steps.** During a canary, turns of one session reach old and new versions. If both rewrite text differently, caches miss and Fable fails. So a release first adds a new detector or translation switched off, and a flag in Redis turns it on for new sessions once every replica has it. A revision that finds an upstream it doesn't know in a session record leaves the record alone.
- **The worker has no traffic to split.** Cloud Run documents no splits for worker pools. The worker is deployed first and must accept events from both versions. Shadow mode does not test it, so it needs its own tests.
- **Deciding is separate from acting.** The request pipeline first produces a decision, then carries it out. Shadow mode runs the first half, which is why this goes into M1 rather than being added later.

The same tagged deploy and comparison work locally with two containers in Docker Compose.

## Open facts

Each is a small throwaway test against real accounts. Most run first. Those that need Google Cloud or Oracle wait for their milestone.
None has run yet: the code follows the providers' documentation where a test would decide.

| | Question | Why it matters | Needs |
|---|---|---|---|
| S1 | Replay recorded Codex sessions from Bedrock on Foundry and the other way round. Which items and fields are refused, with which errors? Is a converted session accepted? Do sub-agents work with the `encrypted` marker removed? | GPT failover and D22, [Failover and encrypted content](#failover-and-encrypted-content). Runs first | AWS, Azure |
| S2 | Does the portable summary keep a Codex session usable after failover? | D3 | AWS, Azure |
| S3 | What happens to Claude thinking blocks from another account, dropped or rejected? Does `drop_block` work on Bedrock? | Claude failover, secret redaction | AWS, Anthropic |
| S4 | Does the token from Claude Code's company sign-in contain the app roles, and how long does it last? Same for `aigw token` | Model access and budgets, [Identity](#identity) | Entra |
| S5 | Which headers does Codex send, and does it use encrypted agent messages? | Session grouping, [Failover and encrypted content](#failover-and-encrypted-content) | Codex, no account |
| S6 | Does Cloud Run let long streams finish during a deploy? It allows 10 seconds after SIGTERM | Deploys | Google Cloud |
| S7 | Does AWS accept a Cloud Run identity token through its built-in Google provider? | No AWS keys | Google Cloud, AWS |
| S8 | Which signing name does Bedrock mantle expect? | Mantle without keys | AWS |
| S9 | How much CPU and memory does mirroring cost the live version at 10%, 50% and 100%? | Default sample size | No account |
| S10 | In an AWS account with mode `none`, does Fable 5.2 answer through the global profile, and which error comes back without approval? The mode is set per region, and AWS doesn't say how it applies to a global profile | Fable with ZDR | AWS |
| S11 | Can a federated service account read the workspace's retention setting? It is a beta field, shown only to enabled organisations | Proof for Anthropic | Google Cloud, Anthropic |
| S12 | Does AgentCore web search store queries? | Web search with ZDR | AWS |
| S13 | Can a Google service account log in to Oracle Cloud without a stored key? | No static credentials | Google Cloud, Oracle |
| S14 | Does Datadog's LLM view accept our OTLP traces? | Teams that watch LiteLLM in Datadog today | Datadog |
| S16 | What does Bedrock deduct at the start if Codex sends no output limit? Does Foundry count cached input? Do our counts match CloudWatch? | Routing by quota | AWS, Azure |
| S15 | Which request fields name another model or change the price, per provider? | Budgets and ZDR can't be bypassed | Every provider |

## Decisions

You settled D16, D20 and D23 yourself and accepted the rest of D1 to D25 as recommended. D23 was reversed later, which brought D27 to D30. Only D26 is open, until M9.

| | Question | Decision or recommendation |
|---|---|---|
| D1 | Converse behind the gateway? | No longer needed. Every model you use has another API |
| D2 | Anthropic by federation instead of API key? | Yes, key as fallback |
| D3 | Pay for a second summary at each compaction? | Yes, for every GPT route |
| D4 | No message broker in v1? | Yes, Redis Streams |
| D5 | Store prompts in the request log? | No. Metadata only. A separate setting, `store.content`, keeps prompts and answers sealed for a set time, for a demonstration or to find out what a request sent. It is `none` unless someone turns it on |
| D6 | Accept only `/v1/systemone`? | Yes. Add `/v1/decisions` on demand |
| D7 | Unknown user with a valid JWT? | Create the record at first sign-in, by default. `auth.users.create: provisioned` refuses them instead, once SCIM provides the users (D30) |
| D8 | Temporary budget grants in the UI? | Yes, with audit. Permanent limits stay in config |
| D9 | Redis outage? | Continue 5 minutes, then block |
| D10 | Static Next.js export in the Go binary? | Yes |
| D11 | Binary name `aigw`? | Yes |
| D12 | Region and data residency? | Global inference by default, EU profiles and deployments for chosen routes. The Google Cloud region is decided before M9 |
| D13 | Sigil for request and secret rules only? | No. Access, routes, translation, MCP sign-in and limits are policies too. What exists stays as data: upstreams, models, groups and the windows of budgets |
| D14 | Shadow without provider calls by default? | Yes. `full` mode only with a dollar cap |
| D15 | Require a clean shadow report before a canary? | Yes in production, with a manual override for emergencies that is audited |
| D16 | Does EFS count as ZDR? | No. It is supported as its own level, `retention: efs` |
| D17 | Accept ZDR that exists only in a contract, with no API to check it? | No. This rules out Claude on Foundry for Fable |
| D18 | Fable on Bedrock alone? | Yes, because AWS rejects the call itself. The price is no failover for Fable |
| D19 | What may someone in no granted group use? | Everything except Fable and Daybreak |
| D20 | Support Oracle Cloud? | Yes, at low priority, in the last milestone |
| D21 | Keep the auto models? | No. Built with simple rules, then removed before release 0.1 until there is a better design |
| D22 | Turn off encryption of Codex sub-agent messages? | Yes, if S1 confirms that both providers accept it. It removes the cause instead of repairing it |
| D23 | Do we need SCIM? | Yes, reversed: users and groups arrive by SCIM, so that group access needs no new app role. Roles in the token keep working, and a request sees both |
| D24 | Web server? | net/http. Gin would be fast enough but adds nothing here |
| D25 | Separate roles for inference and for the UI and usage API? | Yes, same binary |
| D26 | Cloud Run or Kubernetes? | Open until M9. The design works on both |
| D27 | How does Entra authenticate to SCIM? | Three ways. Workload identity federation is the recommended one: Entra presents a signed assertion to `/scim/v2/oauth/token` and gets a token for an hour, and nothing secret is stored on either side. A static bearer token is the fallback, two at once for rotation. The token Entra issues when the secret field is empty also works (`https://sts.windows.net/<tenant>/`, audience `8adf8e6e-67b2-4cf2-a259-e3dc5476c621`), but Microsoft calls it "for testing" and "not recommended", so it isn't the default |
| D28 | Two records for one person? | Never. Match by object ID first, then by sign-in name without case |
| D29 | How do rules name a SCIM group? | By display name or by Entra object ID. A member has both |
| D30 | A valid token of someone SCIM didn't provision? | Accepted by default. `auth.users.create: provisioned` refuses it, except for listed service accounts |

## Milestones

Each one ends in something you can run.

| | Contents | Done when |
|---|---|---|
| M0 | Tests S1 to S5, S8, S10, S12, S14, S15 and S16. S9 follows once M1 runs, S6, S7 and S11 in M9, S13 in M10 | Findings written down, plan corrected |
| M1 | Repo with unifi-cli's tooling and lint rules, config with `resolve` and `diff`, compose with three `serve` replicas, OIDC, Anthropic and Bedrock pass-through for Messages, start and settle scripts with replica cleanup, retention and residency gate, metadata traces, decision and action separated | Claude Code works with company sign-in. Killing a replica under load loses no charge and only its own streams. Scaling from 3 to 6 replicas causes no errors. With ZDR proof removed, a test upstream receives no Fable request by any path, also not as an advisor |
| M2 | App roles, model access, blocking users, catalog, cost, workers, budgets, recovery from a lost Redis | Moving a test user from sales to engineering in Entra gives them Fable and the larger budget with their next token, and moving them back removes both. A blocked user's next request fails. Emptying Redis gives nobody a fresh budget |
| M3 | Responses and Chat, Foundry, Vercel, sealing, failover, routing by quota | A Codex session that started on Bedrock continues on Foundry after a forced outage, and the same the other way round. The test covers tool calls, subagents and a compacted session. No request is refused for its encrypted content, and no session gets stuck. With an artificially small Bedrock quota, the overflow goes to Azure with fewer than 0.1% 429s |
| M4 | Sigil policies, secret detection in `flag` mode, then enforcement | An old Claude Code gets the update message, a planted secret is reported, and with enforcement on it never leaves |
| M5 | Shadow mode and comparison report, with two versions in compose | A planted cost bug shows up in the report, and live budgets stay untouched |
| M6 | Translation in all six directions, automatic prompt caching, System One | Conversion tests pass, with recorded streams |
| M7 | Web search interception | Claude Code and Codex search the web through Bedrock and Chat Completions models |
| M8 | Usage API, UI | A user finds one expensive session by search |
| M9 | Google Cloud: region, Terraform, federated logins, rollout on Cloud Run, then load and failure tests there | No static provider keys except Vercel. Latency targets hold at twice the expected peak |
| M10 | Oracle Cloud | Grok and the dedicated Qwen endpoint answer, with their cost in the usage report |
| Later | EFS, `full` shadow mode, translation to and from Chat Completions beyond what the models need | On demand |

### What is proven so far

This is the state of 21 December 2026.
Every test in the repository runs against the mock provider, the mock issuer and fake cloud APIs, and imitates Claude Code and Codex with requests that were written by hand or recorded from the programs once.
"E2E" below is a case of `mise run e2e`, which runs against the local stack with three replicas, Valkey and Postgres.

| | Built, and what proves it | Still needs a real account |
|---|---|---|
| M0 | Nothing | Every test in [Open facts](#open-facts) |
| M1 | E2E: a request streams and is charged, a killed replica loses no charge and only its own streams, scaling out and in breaks no stream, 120 people at once, and no Fable request leaves once the proof is gone | Sign-in at a real identity provider (S4). Anthropic and Bedrock themselves (S8, S10, S11) |
| M2 | E2E: models and budgets follow the group in the next token, a blocked user stops within seconds, the limits file and a grant work, and an emptied Redis gives nobody a fresh budget | App roles in a token from Entra (S4) |
| M3 | E2E: a session kept the way Codex keeps it, with tool calls and a compaction, survives the outage of either mock provider, each of which refuses the other's encrypted content. The Bedrock quota fills first and the rest goes to Foundry | Real encrypted reasoning and real quotas (S1, S2, S3, S5, S16) |
| M4 | E2E: an old Claude Code is told to update, and a planted secret never leaves | Real traffic in `flag` mode, to see which detectors are quiet enough to enforce |
| M5 | E2E: the same version shows no difference and charges nobody, and a planted cost bug shows up in the report | What mirroring costs the live version (S9) |
| M6 | Golden and fuzz tests for all six directions, on streams written from the providers' documentation. E2E: translation with tools and System One | Streams recorded from real providers, and the fields that name another model (S15) |
| M7 | E2E: a search through the fake search service | AgentCore (S12) |
| M8 | E2E: the usage API finds the expensive session, says whose failure a failed request was, and counts refusals by code. `mise run db:scale` measured the queries on 49 million events | Nothing |
| M9 | `tofu validate` and `tofu test` with fake providers, `kubeconform` on the Kubernetes files, and `mise run test:rollout`, which runs the rollout script against programs that only record how they were called | Everything on Google Cloud: the first `tofu apply`, the logins without keys (S7, S11), streams during a deploy (S6), the rollout script, which has never run there, and the latency at twice the expected peak |
| M10 | Unit tests of the Oracle client's request signing. The example config serves Grok on Oracle before Foundry, and Qwen on a dedicated endpoint | Everything on Oracle Cloud (S13), above all whether a dedicated endpoint answers through the Responses API |
| Since M10 | Users and groups by SCIM: unit tests with the request bodies of Microsoft's documentation and of the RFCs. The decision trace, the record of a refusal and stored content: E2E, one case each, and the sealing in unit tests. `aigw all`: tests that start one on a real Valkey. The sign-in to Valkey with a token: a test against a metadata server of its own. The trial module: `tofu test` with fake providers | A real Entra tenant, Memorystore, Google's load balancer and the first `tofu apply` (P16 to P19) |
| Command line | Golden tests of what `aigw setup` writes for Claude Code, Codex, OpenCode, Kilo Code, Pi and Zed, and of every command's output. Sign-in by browser and by device code against a fake issuer | Each of the six programs started against a gateway, and the device code flow at Entra |

### Checks that only a real provider or client settles

These are smaller than the tests in [Open facts](#open-facts): each is a behaviour the code already has, built from documentation, that one request or one deployment against the real thing confirms or refutes.
All of them pass against the mock, or against a fake of the cloud API.
P1 to P15 are about providers and coding agents, P16 to P19 about the deployment.

| | The gateway assumes | The check | If it is wrong | Needs |
|---|---|---|---|---|
| P1 | Bedrock's runtime endpoint takes betas as `anthropic_beta` in the body of a native Messages request. AWS documents the field for InvokeModel only | Send `Anthropic-Beta: context-1m-2025-08-07` with a prompt over 200,000 tokens to a Claude model on a `bedrock` upstream. It answers 200, and 400 with `betas: header` set on the upstream | Every Claude Code request that carries a beta fails or loses the beta on Bedrock. `betas: header` on the upstream is the way back | AWS |
| P2 | A beta the gateway doesn't know can be passed on | Send a made-up beta name to a Bedrock upstream and record the status and the message | A new beta of a new Claude Code version turns into a 400 for everyone on Bedrock until the gateway knows its name | AWS |
| P3 | Bedrock's mantle endpoint takes the beta as a header | The request of P1 against a model with `endpoint: mantle` | Betas are lost or refused for models served through mantle | AWS |
| P4 | Requests to the mantle endpoint are signed like runtime ones. This is S8 | Any Messages request to a model with `endpoint: mantle` answers 200 | No model with `endpoint: mantle` answers at all: AWS refuses every request | AWS |
| P5 | With `promptCache.inject`, the markers the gateway sets lead to cache hits | Two turns over the model's smallest cacheable size, without `cache_control`. The second answer reports `cache_read_input_tokens` above zero | Nothing fails, and clients that set no markers pay the full input price for every turn | Anthropic, AWS |
| P6 | The same for a translated request | Two Codex turns against a Claude upstream. The second reports cached tokens | Codex on a Claude model costs several times what it should | Anthropic or AWS, Codex |
| P7 | Codex sends tool search items in the shape of the fixture, whose `tool_search` items were written by hand | Record one Codex session with tool search on against the mock, replace `pkg/translate/testdata/requests/responses/codex-tool-search.json`, and run `go test ./pkg/translate/ -run 'ToolSearch\|TestRequests'` | Codex with tool search fails in translation, or the search items are dropped on the way to a Claude model | Codex, no account |
| P8 | Codex accepts the `tool_search_call` the gateway writes for a Claude model | Codex with tool search on and a Claude model runs the search and continues | Codex stops at the first tool search on a Claude model | Anthropic or AWS, Codex |
| P9 | A provider refuses foreign encrypted reasoning in the words the mock copies from Azure and AWS, which is what starts the second conversion | Move a Codex session with reasoning from Bedrock to Foundry with `sealing` off. The conversion retry triggers | The retry never starts, and a session that moved to the other provider ends with that provider's 400 wherever the gateway didn't convert the content beforehand | AWS, Azure |
| P10 | Anthropic's model list has `capabilities.thinking`, `effort`, `image_input` and `pdf_input` | `aigw config resolve` with an Anthropic key, then look for `capabilities.reasoning` and its source in the lock file | What a model can do comes out wrong in `aigw setup` and the model list, and has to be typed into the config | Anthropic |
| P11 | Vercel's tags say what a model can do | `aigw config resolve` against the live list, and compare the `reasoning` and `vision` tags of a few known models | The same as P10, for models behind Vercel | Vercel |
| P12 | GPT-4.1 refuses a reasoning effort, which is why the gateway drops it | Send `reasoning.effort` to gpt-4.1 on Foundry with `capabilities.reasoning: true` | Nothing fails. The gateway drops a parameter the model would have taken, or the rule is not needed | Azure |
| P13 | An issuer may refresh a session without a new ID token, and `aigw token` then says so clearly | `aigw login --token id` at your issuer, wait for the token to end, run `aigw token` | With `--token id`, people are signed out when the first token ends and get a message that doesn't say why | Your issuer |
| P14 | Each coding agent names itself and its session as the gateway reads them. Zed's user agent comes from its source, and the setup header of Claude Code and Codex on `GET /v1/models` is unchecked | One request from each of the six programs against the local stack, then `aigw usage get --by client,session` | Usage by program and by session is wrong: requests land under `unknown` or each turn is its own session, and session budgets and the session's home provider don't hold | The programs, no account |
| P15 | A dedicated Oracle endpoint answers through the Responses API | A request to the Qwen model of the example config | The Qwen model of the example config can't be served, and the Oracle client needs another API | Oracle |
| P16 | Memorystore for Valkey takes the access token of the service account as the password of the user `default`, with the scope `cloud-platform`, and a connection that is replaced after 30 minutes never meets an expired token. User and scope come from the README of the Valkey client for Go, not from Google's page | Deploy the trial module, which creates Valkey with IAM authorization only. The service reports ready, and still serves after two hours. Then start ten replicas in the same second and look for refused sign-ins in the log | The gateway doesn't start at all where Valkey has IAM authorization only. If only the lifetime is wrong, Memorystore closes connections the gateway still uses; the next connection signs in with a current token, so the cost is requests that are decided without the shared state at that moment. `state.redis.username` changes the user; the scope and the 30 minutes are in the code | Google Cloud |
| P17 | Google's external Application Load Balancer adds two addresses to the end of `X-Forwarded-For`, the caller's and its own, so `scim.trustedProxies: 2` names the caller | Send a request with a made-up `X-Forwarded-For` to `/scim/v2/oauth/token` through the load balancer and read the address in the audit entry `scim.token.refuse`. It is yours, and not the made-up one or the load balancer's | Too low a number puts every caller under one limit, so one stranger's refused requests can use up the refusals of the minute, never Entra's own share. Too high a number lets a caller write its own address and get a fresh limit with every request. The audit log names the wrong address in both cases | Google Cloud |
| P18 | Entra's provisioning service presents a signed assertion to `/scim/v2/oauth/token` as RFC 7523 describes, with the issuer, audience, authorized party and client ID its setup screen shows, and then sends users and groups in the forms of Microsoft's documentation | In a test tenant, set up workload identity federation as in [Provision users and groups with Entra](../guides/deploy/entra.md), test the connection, provision one user on demand, then run one full cycle with a group | Federation doesn't work and provisioning needs a static token, which is a secret to store and replace. If a request body differs from the documentation, Entra quarantines the application after repeated errors and no user or group arrives | Entra |
| P19 | The trial module applies in two steps without `-target`: the first apply creates the network, the data stores and the backend service, and the second, with `config_object` set, the service | Follow [Run a trial beside your gateway](../guides/deploy/trial.md) in an empty project, both applies | The first apply fails, most likely at the backend service that has no service behind it yet. The trial then needs `-target` or a change to the module before anyone can start it | Google Cloud |

**Until M9 everything runs locally in compose.** The gateway uses the developer's own short-lived logins there (`aws sso login`, `az login`). The code asks for credentials through one interface, so M9 only adds the Google identity behind it.

Migration runs next to LiteLLM. Move one team after M9, compare both systems' cost figures against provider invoices for two weeks, then move the rest.

### What a grown LiteLLM config teaches

The example config was written from one. What changes when such a config moves over:

| In LiteLLM | Here |
|---|---|
| Deployments that exist only to drop one parameter for Codex | One `drop` rule |
| Display name, access groups and client hints repeated on every deployment | Once per model |
| Deprecated model names as separate deployments | Arms of the models policy that answer with `serve` |
| Prices typed in by hand | Fetched. The host matters: Azure sells Kimi K3.1 Pro from two hosts at different prices, so the catalog matches on the host too |
| EU addresses combined with `global.` profiles | `validate --online` reports that these can run outside the EU |
| Every GPT model at one provider only, because failover breaks on encrypted content | Two upstreams per GPT model, see [Failover and encrypted content](#failover-and-encrypted-content). The second deployment has to exist at the other provider |
| A "restricted" group whose models are also in the general group | A rule with a broad pattern leaves those models out with `except`, and a rule of its own grants them |
| Response cache off, prompt logging off | Same |
| A content filter and a check for unknown MCP servers that are not on by default | Left out until someone needs them |
