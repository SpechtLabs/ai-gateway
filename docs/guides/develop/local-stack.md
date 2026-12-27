---
title: Work on the local stack
icon: mdi:laptop
---

This guide is for people who change the gateway or want to see a feature work before they deploy it.
It covers the jobs the local stack is for: signing in, steering the mock providers, comparing two versions, adding real providers and finding out why a request failed.

You need a clone of the repository, Docker and [mise](https://mise.jdx.dev).
If you haven't started the stack yet, [Run it on your laptop](../../getting-started/quickstart.md) gets you to a first request.

## Start the stack

```bash
mise run dev:up
```

The task builds the image and starts the stack, and ends with `MOCK ONLY` when no key of a real provider is set.
Every port is bound to your machine only, because the mock issuer signs a token for anyone.

| Service | Address | Is |
|---|---|---|
| `gateway` | `http://localhost:8080` | Caddy, which balances over three `serve` replicas |
| `serve` | through the gateway | The inference API |
| `candidate` | none | One more `serve`, which only gets copies of requests during a shadow run |
| `worker` | none | Two replicas that collect ZDR proofs, settle the requests of dead replicas and store usage |
| `admin` | `http://localhost:8082`, and through the gateway under `/ui/`, `/api/` and `/auth/` | The web UI and the usage API |
| `migrate` | none | Brings the database up to date and ends |
| `mock` | `http://localhost:9000` | Three fake providers, a fake OIDC issuer and a fake web search |
| `redis` | `localhost:6380` | Valkey with the shared state |
| `postgres` | `localhost:5433` | Usage, sessions, grants and the audit log |
| `traces` | `http://localhost:3001` | Grafana with the gateway's dashboard, and Loki, Tempo and Prometheus behind it |

The configuration is `deploy/local/aigw.yaml`, and the rules are the policies in `deploy/local/policies`:

| File | Says |
|---|---|
| `access/main.sigil` | `sales` gets Sonnet and Haiku, everyone else the group `general`, and `engineering` also Fable |
| `models/main.sigil` | Claude runs at Anthropic, then Vercel, then the mock, and Fable only where nothing is stored. GPT runs at `mock-bedrock`, then `mock-foundry`. `claude-opus-5` and `haiku` are names that stand for a model |
| `translation/main.sigil` | Every pair of formats is allowed, except Messages for `gpt-6-luna` |
| `budget/main.sigil` | `engineering` has $600 a week |
| `request/main.sigil` | Claude Code older than 2.1.300 is refused |
| `secrets/main.sigil` | A private key blocks the request, and a GitHub token is replaced |
| `tool/main.sigil` | A call of a destructive tool is flagged |

After a change to the configuration, check it with `mise run config:check` and restart `serve`, `candidate`, `worker` and `admin`.
A change to a policy needs no restart: the workers pick it up within about a minute.
`aigw config validate --config deploy/local/aigw.yaml` prints one warning, that a Messages request for `gpt-6-luna` reaches no upstream, which is the pair the translation policy leaves out on purpose.

## Use the mock issuer

The mock signs a token for any name and any groups, valid for an hour:

```bash
TOKEN=$(curl -s 'localhost:9000/token?user=eva&groups=engineering')
curl localhost:8080/v1/messages -H "Authorization: Bearer $TOKEN" \
  -d '{"model":"claude-opus-5-5","max_tokens":100,"messages":[{"role":"user","content":"Hi"}]}'
```

`engineering` may use every model, `sales` only Sonnet and Haiku, and everyone else all models except Fable.

## Open the web UI

Go to `http://localhost:8080/ui/`.
The load balancer of the stack sends `/ui/`, `/api/` and `/auth/` to the admin role and everything else to the gateways, so one address serves the UI and the inference API.
The mock asks who you are: the group `admin` shows every page, `viewer` the same without changes, and without a group you see your own usage.

::: warning This stack keeps every prompt and answer for 72 hours
`deploy/local/aigw.yaml` sets `store.content: full`, so that the web UI can show what a request carried.
Every request, its translated form and its answer are stored in the stack's Postgres for 72 hours, and the group `admin` can read them.
That includes requests to real providers once you [add their keys](#add-real-providers): what you send through this stack to a real model is on your disk for three days.
Set `store.content: none` in that file if you don't want that.
[Stored content is a setting](../../understanding/data.md#stored-content-is-a-setting) explains what is kept and who may read it.
:::

The same numbers are available on the command line:

```bash
export AIGW_ADMIN_URL=http://localhost:8082
export AIGW_TOKEN=$(curl -s 'localhost:9000/token?user=root&groups=admin')
bin/aigw usage get --by model --everyone
```

## Change how the mock behaves

```bash
# 100 pieces, one every 50 ms
curl -X PUT localhost:9000/control/behavior -d '{"chunks":100,"chunkDelayMillis":50}'
# withdraw the proof that nothing is stored, which pauses Fable within seconds
curl -X PUT localhost:9000/control/retention -d '{"level":"standard"}'
# what the provider received, without the prompts
curl localhost:9000/control/requests
curl -X POST localhost:9000/control/reset
```

These addresses control the provider of the Claude models.
The GPT models run at two others, `localhost:9000/bedrock/control/...` and `localhost:9000/foundry/control/...`, which can't read each other's encrypted reasoning.

## See the features work

- **Failover.** `curl -X PUT localhost:9000/bedrock/control/behavior -d '{"status":503}'` takes the first GPT provider down. Requests for `gpt-6.1-sol` then go to the second one, also in the middle of a session. `curl -X POST localhost:9000/control/reset` brings it back. [How failover keeps a session alive](../../understanding/failover.md) explains what you see.
- **Quota.** `mock-bedrock` has 400,000 tokens per minute. Above 80% new sessions go to `mock-foundry`.
- **Budgets.** The user `tiny` has $0.0001 a week, from `deploy/local/limits.csv`. Once that is spent, which takes a handful of requests, they get status 429 with the time the budget starts over.
- **Secrets.** A private key in a prompt stops the request, and a GitHub token is replaced by a placeholder. The rules are in `deploy/local/policies`.
- **Web search.** The mock can't search, so the gateway answers Claude Code's search tool itself. `curl localhost:9000/control/searches` shows the queries.

## Compare two versions

Start the candidate with a wrong price, and let it compare itself with the live replicas.
This needs `AIGW_ADMIN_URL` and `AIGW_TOKEN` from [above](#open-the-web-ui).

```bash
AIGW_CANDIDATE_SONNET_OUTPUT=12 docker compose -f deploy/compose.yaml up -d --wait candidate
bin/aigw shadow start --tag candidate --sample 100% --for 5m
# send a few requests to claude-sonnet-5-5, then
bin/aigw shadow report
```

The report lists the difference in cost with example requests.
A shadow run calls no provider and charges nobody.
[See what a change does before it ships](../configure/preview-a-change.md) uses the same comparison for a change of the configuration or the policies.

## Sign in through tsidp

1. Your tailnet policy needs a grant for tsidp.
   `allow_dcr` lets you register the app, and `extraClaims` puts your groups into the token:

   ```json
   {
     "src": ["group:admins"],
     "dst": ["tag:tsidp"],
     "app": {
       "tailscale.com/cap/tsidp": [
         { "allow_dcr": true, "extraClaims": { "groups": ["engineering"] } }
       ]
     }
   }
   ```

   Without `groups` you can still sign in, but Fable stays closed.
1. Register the app once. This writes three lines to `deploy/.env`, which git ignores: `AIGW_OIDC_ISSUER`, `AIGW_OIDC_CLIENT_ID` and `AIGW_OIDC_CLIENT_SECRET`.
   The web UI and `aigw login` both sign in with this one app.
   If you open the stack from another device, set `AIGW_PUBLIC_URL` first, as described below, so that the app gets the right redirect address:

   ```bash
   mise run dev:tsidp https://idp.example.ts.net
   ```

1. Restart the stack with the new settings, and sign in. `dev:login` asks the stack where to sign in, and the session goes into your keychain:

   ```bash
   mise run dev:up
   mise run dev:login
   ```

1. Let Claude Code ask for a token whenever it needs one.
   Put the absolute path of the binary into a settings file, such as `local.json`:

   ```json
   {
     "apiKeyHelper": "/path/to/ai-gateway/bin/aigw token",
     "env": {
       "ANTHROPIC_BASE_URL": "http://localhost:8080",
       "CLAUDE_CODE_API_KEY_HELPER_TTL_MS": "50000"
     }
   }
   ```

   ```bash
   claude --settings local.json
   ```

   tsidp's tokens last five minutes, and `aigw token` never returns one with less than a minute left.
   That's why the helper has to run again after 50 seconds.

No tsidp in your tailnet? Put an auth key into `TS_AUTHKEY` in `deploy/.env` and start one with `docker compose -f deploy/compose.yaml --profile tsidp up -d tsidp`.

## Open the stack from another device

Every port is bound to your machine, so another device in the tailnet needs `tailscale serve`.
Port 8080 carries everything: the inference API under `/v1/` and the web UI under `/ui/`.

```bash
tailscale serve --bg --https=8443 http://127.0.0.1:8080
```

Set `AIGW_PUBLIC_URL` in `deploy/.env` to that address and run `mise run dev:up` again.
The web UI, its sign-in, `aigw login`, Claude Code and Codex all use it.
Codex only reads the model list from an `https` address, which this gives you.

The web UI signs in at the mock by default, which only works on your own machine.
With the three `AIGW_OIDC_*` lines it signs in at your issuer instead.
An app you registered before you set `AIGW_PUBLIC_URL` also needs `https://<machine>.<tailnet>.ts.net:8443/auth/callback` as a redirect address.
`AIGW_ADMIN_GROUP` names one of your groups at tsidp whose members get the admin pages.
Never publish port 9000: the mock there signs a token for anyone.

## Run one process without compose

The stack above is the whole deployment in small.
To try a change to the gateway against a Postgres and a Valkey you already have on your machine, one process is enough: `aigw all` runs the gateway, the worker and the web UI on one port.

Build both binaries, with the web UI in them, and start the mock, which is the provider and the issuer at once:

```bash
mise run web:build
mise run build
bin/aigw-mock          # listens on 127.0.0.1:9000; MOCK_LISTEN and MOCK_ISSUER_URL change that
```

If you have no Postgres or Valkey, these two are the images the stack uses:

```bash
docker run -d --name aigw-postgres -p 5432:5432 -e POSTGRES_PASSWORD=local postgres:19-alpine
docker run -d --name aigw-valkey -p 6379:6379 valkey/valkey:9.2-alpine
```

A configuration for this needs two things that only an error message tells you otherwise.
`development: true` allows an upstream of type `mock` and an issuer without TLS, and `store.postgres.tls: disable` is for a Postgres without a certificate, because the default is `verify-full`.

```yaml
development: true                        # allows the mock upstream and an issuer without TLS

server:
  listen: "127.0.0.1:8080"
  publicURL: "http://localhost:8080"

state:
  redis: { address: "localhost:6379" }

store:
  postgres:
    address: "localhost:5432"
    database: postgres
    username: postgres
    password: "env://AIGW_POSTGRES_PASSWORD"
    tls: disable                         # the default, verify-full, needs a certificate

auth:
  adminGroups: [admin]
  issuers:
    - name: mock
      issuer: "http://localhost:9000"
      audiences: [aigw-local]
      userClaim: sub
      nameClaim: email
      groupsClaim: roles

upstreams:
  mock:
    type: mock
    baseURL: "http://localhost:9000"
    residency: global
    models:
      - model: claude-sonnet-5-5
        price: { input: 2, output: 10, cacheRead: 0.1, cacheWrite: 2.5, cacheWrite1h: 4 }

modelGroups:
  general: ["*"]

budgets:
  - name: weekly
    window: { type: fixed, every: week }
    default: 50

policies: ./local-policies

models:
  - name: claude-sonnet-5-5
```

A model needs three policies: one gives people the model group, one sends the model to the upstream, and one lets the request's format through.
Save them in the directory `local-policies`.

`local-policies/access.sigil`:

```sigil
policy local.access: GatewayAccess@1

when true {
  models(reason: everyone, groups: ["general"])
}
```

`local-policies/models.sigil`:

```sigil
policy local.models: GatewayModel@1

match model.name {
  like "*" => route(reason: only_provider, via: [Step(upstream: "mock")])
}
```

`local-policies/translation.sigil`:

```sigil
policy local.translation: GatewayTranslation@1

when from == to {
  pass(reason: same_format)
}
```

Save it as `aigw.yaml` and start the gateway in a second terminal:

```bash
export AIGW_POSTGRES_PASSWORD=local
bin/aigw all --migrate --config aigw.yaml
```

`--migrate` creates the tables before the process answers.
The token and the request are the ones of the [quickstart](../../getting-started/quickstart.md#send-a-request), and the web UI is at `http://localhost:8080/ui/`.
This configuration passes `aigw config validate`, with one warning: requests in the formats Responses and Chat Completions reach no upstream, because the translation policy has the one rule.
It has no secret detection, one model and the three policies a model needs, so add what your change needs from `deploy/local/aigw.yaml` and `deploy/local/policies`.

## Add real providers

Copy the two key lines from `deploy/.env.example` to `deploy/.env`, fill in what you have, and run `mise run dev:up` again.
Claude models then go to Anthropic if its key is set, then to Vercel, then to the mock.
If one fails, the next one takes over, so an answer with the mock's sentence means that the real ones didn't work.

The stack looks the same with and without keys, so `mise run dev:up` ends with a line that says which it is: `REAL PROVIDERS: requests to anthropic are billed`, or `MOCK ONLY`.
The line comes from the containers that run, not from `deploy/.env`.
When the build or the start fails, the task fails with `FAILED`, and its last line is about the stack an earlier start left running, which still has the keys it got then.
`deploy/local/providers.sh` prints the line alone, and `mise run e2e` runs it first and stops unless it says `MOCK ONLY`.
`GET /api/v1/upstreams` says the same for each upstream in its `mock` field.
The end-to-end suite and load tests belong on the mock: start the stack with both key variables empty for them.

Fable needs a proof that the provider stores nothing, and with these keys it still runs on the mock only.
Anthropic's API gives a proof for a `workspace`, which the local config doesn't set, and no provider behind Vercel serves Fable without storing it, so the gateway skips both.
The log line of each request names the `upstream` that served it.

## Watch the traffic

Grafana at `http://localhost:3001` opens with the gateway's dashboard, without a sign-in.
The container behind it also runs Prometheus for the metrics, Tempo for the traces and Loki for the logs, and it keeps its data across restarts.

The dashboard shows requests, latency, tokens and spend by model, by provider and by program, and the failovers between providers.
Its last row lists the gateway's log lines and the slowest requests.
A click on a trace shows where the time of that request went, and a log line links to its trace.

The dashboard is empty until the gateway has traffic.
Use a coding agent through the gateway, or run the end-to-end tests with `mise run e2e`.
[Watch the gateway](../operate/observe.md) describes the rows and how to get from a panel to one request.

The file Grafana shows is `deploy/dashboards/aigw-gateway.json`.
Don't edit it: the panels are described in `pkg/dashboard`, and `mise run dashboards` writes the file again.

## Find out why a request failed

The response header `X-Aigw-Request-Id` is also in the logs:

```bash
docker compose -f deploy/compose.yaml logs serve | grep 019b76da-a800-79dd-84e4-61268c8034f5
```

Prompts and answers are in neither the logs nor the traces.
In this stack they are in Postgres for 72 hours, as the warning under [Open the web UI](#open-the-web-ui) says, and an admin can open them from the request in the web UI.
`bin/aigw usage explain <request ID>` shows which providers the request went to and why.
The same lines are in Grafana under Explore, Loki, where `{service_name="aigw"} |= "019b76da-a800-79dd-84e4-61268c8034f5"` finds a request on every replica at once.
For a refused token, the line `token refused` has the `cause`.
[Troubleshooting](../operate/troubleshooting.md) lists every refusal by its status and message.

## After an update of Postgres

The stack keeps its database in a Docker volume, and a new major version of Postgres doesn't start on the files of the one before.
`mise run dev:up` then ends with `container aigw-postgres-1 exited (1)`, and `docker logs aigw-postgres-1` names the directory of the old version.

If nothing in the stack is worth keeping, delete its data and start again:

```bash
mise run dev:down
mise run dev:up
```

To keep the data, dump it with the old version before you start the new one.
Replace `18` with the version the logs name, in the image and in the path:

```bash
docker run -d --name aigw-pg-old -v aigw_postgres:/var/lib/postgresql -e POSTGRES_HOST_AUTH_METHOD=trust postgres:18-alpine
docker exec aigw-pg-old pg_dumpall -U postgres > aigw-local.sql
docker rm -f aigw-pg-old
docker run --rm -v aigw_postgres:/var/lib/postgresql alpine rm -rf /var/lib/postgresql/18
docker compose -f deploy/compose.yaml up -d --wait postgres
docker exec -i aigw-postgres-1 psql -U postgres -q -f - < aigw-local.sql
mise run dev:up
```

The restore reports that the role `postgres` and the database `aigw` exist already, which is expected.
A deployment's database is no container of this stack, and is upgraded the way its provider describes.
