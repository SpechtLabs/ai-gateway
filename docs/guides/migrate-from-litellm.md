---
title: Move over from LiteLLM
order: 40
icon: mdi:swap-horizontal
---

This guide is for a team that runs LiteLLM today and wants to point the same clients at this gateway.
It lists what clients keep, what they lose, where each LiteLLM setting goes, and what isn't equal yet.

::: warning Not tested against real providers
Everything here ran against the mock providers of the local stack.
No request has reached AWS, Azure, Oracle or Anthropic through this gateway yet.
Run the [shadow comparison](rollout.md) with real traffic before you move a single user.
:::

## What clients keep

A client that speaks one of the three API formats and signs in with a token of your identity provider needs a new address and nothing else.
A setup tool that was written against LiteLLM is another matter: it keeps the parts below and loses [the ones after them](#what-clients-lose).

- The same model names. `docs/config.example.yaml` offers every name of the LiteLLM configuration it was written from, the two aliases and the two automatic models included.
- The same paths, with and without `/v1`: `/v1/messages`, `/messages`, `/v1/responses`, `/responses`, `/v1/chat/completions`, `/chat/completions`, `/v1/models` and `/models`.
- The model lists that setup tools read: `GET /model/info`, `GET /v1/model/info` and `GET /model_group/info`, with the fields in the table below.
- Your own keys in `model_info`. Whatever you write under `metadata` of a model appears there as you nested it. A tool that reads its settings from a key of its own, such as `model_info.acme.priority`, needs them under that key in your configuration, as in the example below. The gateway doesn't know any tool's key and adds none.
- Aliases in the lists. An alias with a `displayName` or `metadata` of its own is listed like a model, with `alias_of` naming the model behind it. An alias written as `name: target` stays out of the lists and keeps working.
- The health checks `GET /health/liveliness` and `GET /health/readiness`. They answer like `/healthz` and `/readyz`: a status, and nothing about models.
- The session header. `X-Litellm-Session-Id` groups requests into a session like the headers of Claude Code and Codex do.
- Request tags. Up to eight tags from `X-Litellm-Tags` or `X-Aigw-Tags` are stored with the usage event, where a filter such as `"ci" in tags` finds them. Tags never become labels of a metric.
- The release tag of a setup tool. A tag such as `acme-2026.11.0` in `X-Litellm-Tags` counts as the tool `acme` in version `2026.11.0`, so a rule about old releases keeps working without a new release of the tool.

```yaml
models:
  - name: claude-sonnet-5-5
    displayName: Claude Sonnet 5.5
    metadata:
      acme: { clients: [claude, codex], priority: 355 }   # shows up as model_info.acme

aliases:
  claude-sonnet-5: claude-sonnet-5-5                      # not listed
  sonnet:                                                 # listed, with alias_of
    model: claude-sonnet-5-5
    displayName: Sonnet (latest)
    metadata:
      acme: { clients: [claude], priority: 100 }
```

`model_info` has these fields when the gateway knows the fact. A field it doesn't know is left out; it is never guessed as `false`.

| Field | Content |
|---|---|
| `max_input_tokens`, `max_output_tokens`, `max_tokens`, `context_window` | Sizes in tokens |
| `input_cost_per_token`, `output_cost_per_token`, `cache_read_input_token_cost` | US dollars for one token |
| `cache_creation_input_token_cost`, `cache_creation_input_token_cost_above_1hr` | Writing to the prompt cache for five minutes and for an hour |
| `input_cost_per_token_above_200k_tokens` and its siblings | The rates of a price tier, named after the tier's threshold |
| `supports_vision`, `supports_pdf_input`, `supports_function_calling`, `supports_reasoning` | What the model takes. Set `capabilities` of the upstream model when the gateway has it wrong |
| `input_modalities` | `text`, plus `image` and `pdf` where they apply |
| `mode`, `display_name`, `access_groups`, `alias_of` | `chat` or `responses`, the name for people, the groups that may use it, and the model behind an alias |

An automatic model shows the smallest context window and output limit of all the models it can pick, and an ability only when every one of them has it.

## What clients lose

- Virtual keys. The gateway accepts tokens of your identity provider and of GitHub Actions, and nothing else. A request with an `sk-` key gets a 401 that says API keys don't work here.
- LiteLLM's management API: keys, teams, users, spend logs and `/public/model_hub`. Usage and budgets are in [the gateway's own API](../reference/api.md) and in the web UI.
- LiteLLM's usage paths. `/user/info`, `/user/daily/activity` and `/team/list` answer 404. A setup tool that shows spend or a budget from them shows an error or nothing until it reads `GET /api/v1/budgets/me` and `GET /api/v1/usage/summary` instead.
- Stored responses. `previous_response_id`, `background` and `service_tier` other than the default are refused with a message that names the alternative.
- Other fields in the model lists. The gateway fills the fields named above. A tool that reads `litellm_params` gets the model name there and nothing about the upstream.

So an old setup tool doesn't keep working by a change of its address alone.
Listing models and writing client configurations from `/model/info` works. Its sign-in works if it already uses a token of your identity provider. Anything it does with keys, spend, users or teams stops.
List the paths your tool calls before the switch, and try it against a test gateway.

## Where each setting goes

| LiteLLM | Gateway |
|---|---|
| `model_list` entries with `order` | `upstreams` say where a model runs, `routes` give the order |
| `litellm_params.model` | `id` of the model at the upstream, looked up for known models |
| `tpm` | `quota.tokensPerMinute`, with `quota: { source: auto }` to follow the provider's numbers |
| `additional_drop_params` | `dropParams` of the upstream, also for nested fields such as `reasoning.effort` |
| `tag_regex` to treat a client differently | `clients` in a `dropParams` rule |
| prices in `model_info` | looked up from the providers' price lists and pinned in the lock file; `price` overrides |
| `cost_discount_config` | `discount` of the upstream |
| `access_groups` | `modelGroups` and `modelAccess` |
| `auto_router/complexity_router` | `auto` of a model |
| `router_settings` | `failover` |
| `litellm_jwtauth` | `auth.issuers` |
| `enforce_rbac` with `user_allowed_roles` | `modelAccess.default: []` and one grant per role |
| `proxy_admin`, `proxy_admin_viewer` | `auth.adminGroups`, `auth.viewerGroups` |
| SCIM under `/scim/v2` | `scim`, on the address of the `admin` role |
| `search_tools` and `websearch_interception` | `webSearch` |
| `guardrails` with custom code | Sigil policies in `policies/` |
| `store_prompts_in_spend_logs: false` | `telemetry: { content: none }`, which is the default |
| `oci_*` parameters | `signing`, `region` and `compartment` of an `oracle` upstream |
| `oci_endpoint_id` | `id` of the model, on an upstream of its own |

You can keep the role names of your identity provider.

```yaml
auth:
  adminGroups: [proxy_admin]
  viewerGroups: [proxy_admin_viewer]

modelAccess:
  default: []                            # nobody gets in without a role
  grants:
    - { group: internal_user, models: [general] }
```

## Guardrails become policies

A guardrail with Python code becomes a few lines of [Sigil](https://github.com/spechtlabs/sigil).
A policy sees the client, the setup tool, the model, the user's groups and the request headers that can't carry a credential.
Rules about requests go into `policies/request`, rules about secrets in prompts into `policies/secrets`, and rules about the tools of MCP servers into `policies/tool`.

```sigil
policy gateway.request: GatewayRequest@1

let agent = request.headers["user-agent"]

when agent like "badclient/*" or request.headers has "x-badclient-session-id" {
  deny(reason: client_blocked, message: "This gateway doesn't serve BadClient.")
}

let development = setup.version like "*-dev" or setup.version like "*-dev.*"

when setup.tool == "acme" and not development and older_than(setup.version, "2026.11.0") {
  deny(reason: setup_too_old, message: "Run `acme update`, then start a new session.")
}

when client.name in ["codex", "opencode"] and setup.tool != "acme" {
  flag(reason: not_configured, message: "Run `acme client configure all`.")
}
```

The release tag may carry a suffix. `acme-2026.10.0-dev` has the version `2026.10.0-dev`, which the rule above exempts, and `acme-2026.11.0+4f2a91c` has a build label that `older_than` ignores.
Without the exemption a `-dev` version counts as older than the release of the same number.

`flag` lets the request through and records what a `deny` would have said, so you can watch a rule before it refuses anyone.
Write a case for each rule in `main_test.yaml` and run both commands before you deploy.

```bash
aigw policy check policies
aigw policy test policies
```

A guardrail that refuses virtual keys has no counterpart, because the gateway has none.

## Pipelines and applications

In LiteLLM, a pipeline or an application is a user that somebody creates through the management API, with its own models and budget.
Here it is a line in the configuration, and the pipeline signs in with the token its platform gives it.

```yaml
auth:
  issuers:
    - name: github-actions
      issuer: "https://token.actions.githubusercontent.com"
      audiences: [aigw]
      match: { repository_owner_id: "<numeric-id>" }
      userClaim: repository
      groups: [ci]

modelAccess:
  grants:
    - { group: ci, models: [] }                             # a token alone gets nothing
    - { user: "github-actions:example-org/code-review", models: [sonnet] }   # only the ones named here

budgets:
  - name: pipelines                                         # no default: only for the ones listed
    window: { type: fixed, every: month }
    limits:
      - { user: "github-actions:example-org/code-review", limit: 2000 }
```

A repository of your organisation that nobody listed gets status 403 for every model.
Give the group `ci` the limit `unlimited` in the budgets meant for people, as the example configuration does, so that only the monthly budget counts for a pipeline.

An application that signs in at your identity provider with its own client is the same: its issuer entry sets a group, and a grant names its ID.
Who owns a pipeline and whom to ask about it goes into a comment next to its line, and the history of the file says who added it.

The token of a public issuer proves which repository runs, not where.
If your pipelines run on your own runners, set `api_allowed_cidrs` as in [Deploy on Google Cloud](deploy-google-cloud.md#limit-who-can-reach-it).

## Budgets and groups

- **Limits are in files, not in a database.** The configuration holds the defaults and the limits of groups, and a CSV file in a bucket (`userLimits`) holds limits of single people, which the gateway reads again within a minute. In the web UI an admin grants extra money until a window ends and blocks a person. Nobody edits a limit there.
- **A monthly budget** is `window: { type: fixed, every: month }`. The example configuration uses a session and a week, because short windows stop a runaway agent sooner. Use the month if people are used to it.
- **Groups come from the token, from SCIM, or from both.** The app roles in the `roles` claim work as they did, with the names they have, and nothing in your app registrations changes. For a group that has no app role, let Entra send it: [Provision users and groups with Entra](provision-users-and-groups.md) sets up SCIM, and a rule then names the Entra group by its display name or its object ID.
- **One person is one user.** Where a token names a person by object ID and SCIM names them by sign-in name, as Entra's usual mapping does, a proxy can end up with two records for one person. The gateway matches the two by object ID and then by sign-in name, and counts usage under the object ID only.
- **Users aren't imported.** A person becomes a user with their first request, or when Entra provisions them. To refuse people Entra didn't send, set `auth.users.create: provisioned`.
- **There is no budget that a team shares.** Every budget counts one person, and `spendAlerts` watches the total.
- **Spend isn't imported.** Budgets start at zero on the day of the switch. Switch on the first day of a window if a second budget in the same month matters to you, or put lower limits for the people who are close to theirs into the CSV file for that month.

## What isn't equal yet

- **Automatic models pick by simpler facts.** LiteLLM's complexity router scores the prompt text. The gateway looks at the size of the first request, whether it offers tools, and the effort the client asks for. Both keep one model for the whole session.
- **Cache points for native Anthropic requests are off by default.** LiteLLM's `enable_anthropic_prompt_caching` adds them. Claude Code sets its own, and requests the gateway translates to Claude get them, so this only matters for scripts that call `/v1/messages` without `cache_control`. For those, set [`promptCache.inject`](../reference/configuration.md#upstreams) on the upstream or the model.
- **A dedicated Oracle endpoint goes through the Responses API.** Oracle documents the endpoint's OCID as `model` for that API only, so the example lists the model with `formats: [responses]` and the gateway translates other clients. Nobody has tried it against Oracle.
- **Grok models without reasoning reject `reasoning_effort`.** Add `dropParams: [{ models: ["grok-*"], params: ["reasoning_effort"] }]` to the Oracle upstream, with the patterns of your non-reasoning models.
- **Oracle still needs a user's signing key.** It is the one static credential in the example.
- **Datadog's LLM view is unproven.** The gateway sends traces and metrics over OTLP without prompts. Whether Datadog shows them like LiteLLM's own integration is an open question in the plan (S14).
- **No response cache.** If your LiteLLM has its cache switched on for no call types, which is common for coding agents, nothing changes in practice.

## Switch over

1. Copy `docs/config.example.yaml`, fill in your accounts and run `aigw config validate`. It lists the groups your rules use, which you compare with the app roles of your identity provider. [Write the configuration](configure.md) explains the parts of the file.
1. Port your guardrails and run `aigw policy test`.
1. Deploy the gateway next to LiteLLM, as in [Deploy on Google Cloud](deploy-google-cloud.md). For a first look with real traffic, [Run a trial beside your gateway](trial-beside-a-gateway.md) is the smaller step: one service that takes over LiteLLM's sign-in at the providers and can be removed again.
1. Point one client at it and work through [Connect a client](../getting-started/connect-a-client.md).
1. Move users in groups. Where a setup tool writes the client configuration, check it against [what clients lose](#what-clients-lose) first: a tool that only lists models and writes addresses moves with a new address, and one that also reads spend or manages keys needs a release that uses the gateway's API, or `aigw setup` in its place. LiteLLM keeps running until the last group has moved.

Budgets start at zero on the day of the switch, as [Budgets and groups](#budgets-and-groups) describes.
[Go live](go-live.md) puts these steps in order with a check after each, and says which of them nobody has done yet.
