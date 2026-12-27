---
title: Move over from LiteLLM
icon: mdi:swap-horizontal-bold
---

This guide is for a team that runs LiteLLM today and wants to point the same clients at this gateway.
It lists what clients keep, what they lose, where each LiteLLM setting goes, and what isn't equal yet.

::: tip Compare before you move
Run the [shadow comparison](rollout.md) or [a trial beside LiteLLM](trial.md) with real traffic before you move the first group.
:::

## What clients keep

A client that speaks one of the three API formats and signs in with a token of your identity provider needs a new address and nothing else.
A setup tool that was written against LiteLLM is another matter: it keeps the parts below and loses [the ones after them](#what-clients-lose).

- The same model names. `docs/config.example.yaml` and the example policies offer every name of the LiteLLM configuration they were written from, the two short names included.
  The two automatic models are not offered, see [what isn't equal yet](#what-isnt-equal-yet).
- The same paths, with and without `/v1`: `/v1/messages`, `/messages`, `/v1/responses`, `/responses`, `/v1/chat/completions`, `/chat/completions`, `/v1/models` and `/models`.
- The model lists that setup tools read: `GET /model/info`, `GET /v1/model/info` and `GET /model_group/info`, with the fields in the table below.
- Your own keys in `model_info`. Whatever you write under `metadata` of a model appears there as you nested it. A tool that reads its settings from a key of its own, such as `model_info.acme.priority`, needs them under that key in your configuration, as in the example below. The gateway doesn't know any tool's key and adds none.
- Short names. A name that the models policy answers with `serve` keeps working, and the answer carries the name the client sent. With an entry of its own under `models` it is listed like a model, with `alias_of` naming the model behind it, and without one it stays out of the lists.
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
```

A short name is an arm of the models policy:

```sigil
match model.name {
  "claude-sonnet-5" => serve(reason: short_name, as: "claude-sonnet-5-5")
}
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
| `mode`, `display_name`, `access_groups`, `alias_of` | `chat` or `responses`, the name for people, an empty list because the gateway has no groups of models, and the model behind a name that a rule answers with `serve` |

## What clients lose

- Virtual keys. The gateway accepts tokens of your identity provider and of GitHub Actions, and nothing else. A request with an `sk-` key gets a 401 that says API keys don't work here.
- LiteLLM's management API: keys, teams, users, spend logs and `/public/model_hub`. Usage and budgets are in [the gateway's own API](../../reference/api.md) and in the web UI.
- LiteLLM's usage paths. `/user/info`, `/user/daily/activity` and `/team/list` answer 404. A setup tool that shows spend or a budget from them shows an error or nothing until it reads `GET /api/v1/budgets/me` and `GET /api/v1/usage/summary` instead.
- Stored responses. `previous_response_id`, `background` and `service_tier` other than the default are refused with a message that names the alternative.
- Other fields in the model lists. The gateway fills the fields named above. A tool that reads `litellm_params` gets the model name there and nothing about the upstream.

So an old setup tool doesn't keep working by a change of its address alone.
Listing models and writing client configurations from `/model/info` works. Its sign-in works if it already uses a token of your identity provider. Anything it does with keys, spend, users or teams stops.
List the paths your tool calls before the switch, and try it against a test gateway.

## Where each setting goes

| LiteLLM | Gateway |
|---|---|
| `model_list` entries with `order` | `upstreams` say where a model can run, and a `route` of the models policy gives the order |
| `litellm_params.model` | `id` of the model at the upstream, looked up for known models |
| `tpm` | `quota.tokensPerMinute`, with `quota: { source: auto }` to follow the provider's numbers |
| `additional_drop_params` | A `drop` rule of the translation policy, also for nested fields such as `reasoning.effort` |
| `tag_regex` to treat a client differently | `client.name` in the condition of a `drop` rule |
| prices in `model_info` | looked up from the providers' price lists and pinned in the lock file; `price` overrides |
| `cost_discount_config` | `discount` of the upstream |
| `access_groups` | Rules of the access policy, which name the models or a pattern over their names. A list that several rules use is a `let` |
| `auto_router/complexity_router` | Nothing. A `serve` rule can answer the old name with one model |
| `router_settings` | `failover` |
| `litellm_jwtauth` | `auth.issuers` |
| `enforce_rbac` with `user_allowed_roles` | One rule of the access policy per role, and none under `when true` |
| `proxy_admin`, `proxy_admin_viewer` | `auth.adminGroups`, `auth.viewerGroups` |
| SCIM under `/scim/v2` | `scim`, on the address of the `admin` role |
| `search_tools` and `websearch_interception` | `webSearch` |
| `guardrails` with custom code | Rules of the request policy |
| `store_prompts_in_spend_logs: false` | `telemetry: { content: none }`, which is the default |
| `oci_*` parameters | `signing`, `region` and `compartment` of an `oracle` upstream |
| `oci_endpoint_id` | `id` of the model, on an upstream of its own |

You can keep the role names of your identity provider.

```yaml
auth:
  adminGroups: [proxy_admin]
  viewerGroups: [proxy_admin_viewer]
```

```sigil
policy gateway.access: GatewayAccess@1

// Nobody gets a model without a role, because no rule applies to them.
when "internal_user" in user.groups {
  models(reason: internal_users, names: ["*"])
}
```

## Guardrails become policies

A guardrail with Python code becomes a few lines of [Sigil](https://github.com/spechtlabs/sigil).
A policy sees the client, the setup tool, the model, the user's groups and the request headers that can't carry a credential.
Rules about requests are policies of the kind `GatewayRequest`, rules about secrets in prompts of the kind `SecretFinding`, and rules about the tools of MCP servers of the kind `GatewayTool`; the repository's `policies` directory has an example of each.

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
Write a case for each rule in the `main_test.yaml` next to the policy and run both commands before you deploy.
[Screen requests and secrets](../policies/screening.md) has the steps for each kind of rule.

```bash
aigw policy check policies
aigw policy test policies
```

A guardrail that refuses virtual keys has no counterpart, because the gateway has none.

## Pipelines and applications

In LiteLLM, a pipeline or an application is a user that somebody creates through the management API, with its own models and budget.
Here it is an issuer in the configuration and two rules, and the pipeline signs in with the token its platform gives it.

```yaml
auth:
  issuers:
    - name: github-actions
      issuer: "https://token.actions.githubusercontent.com"
      audiences: [aigw]
      match: { repository_owner_id: "<numeric-id>" }
      userClaim: repository
      groups: [ci]

budgets:
  - name: pipelines                                         # no default: only for the ones a rule names
    window: { type: fixed, every: month }
```

The access policy gives the group `ci` nothing, and the one pipeline its models:

```sigil
when "ci" not in user.groups {
  models(reason: everyone, names: ["*"], except: ["claude-fable-*", "gpt-daybreak-*"])
  servers(reason: everyone, names: ["docs", "github"])
}

when user.id == "github-actions:example-org/code-review" {
  models(reason: review_pipeline, names: ["claude-sonnet-*"])
}
```

The budget policy gives it a monthly limit:

```sigil
when "ci" in user.groups {
  unlimited(reason: pipelines_have_a_monthly_budget, budget: "session")
  unlimited(reason: pipelines_have_a_monthly_budget, budget: "weekly")
}

when user.id == "github-actions:example-org/code-review" {
  limit(reason: review_pipeline, budget: "pipelines", dollars: 2000)
}
```

A repository of your organisation that no rule names gets status 403 for every model.
The `unlimited` rules take the budgets meant for people away from the group `ci`, so that only the monthly budget counts for a pipeline.

An application that signs in at your identity provider with its own client is the same: its issuer entry sets a group, and a rule names its ID.
Who owns a pipeline and whom to ask about it goes into a comment next to its rule, and the history of the file says who added it.

The token of a public issuer proves which repository runs, not where.
If your pipelines run on your own runners, set `api_allowed_cidrs` as in [Deploy on Google Cloud](google-cloud.md#limit-who-can-reach-it).

## Budgets and groups

- **Limits are in files, not in a database.** The configuration holds the defaults, the budget policy holds the limits of groups, and a CSV file in a bucket (`userLimits`) holds limits of single people. The gateway reads the policies and the CSV file again within a minute. In the web UI an admin grants extra money until a window ends and blocks a person. Nobody edits a limit there.
- **A monthly budget** is `window: { type: fixed, every: month }`. The example configuration uses a session and a week, because short windows stop a runaway agent sooner. Use the month if people are used to it.
- **Groups come from the token, from SCIM, or from both.** The app roles in the `roles` claim work as they did, with the names they have, and nothing in your app registrations changes. For a group that has no app role, let Entra send it: [Provision users and groups with Entra](entra.md) sets up SCIM, and a rule then names the Entra group by its display name or its object ID.
- **One person is one user.** Where a token names a person by object ID and SCIM names them by sign-in name, as Entra's usual mapping does, a proxy can end up with two records for one person. The gateway matches the two by object ID and then by sign-in name, and counts usage under the object ID only.
- **Users aren't imported.** A person becomes a user with their first request, or when Entra provisions them. To refuse people Entra didn't send, set `auth.users.create: provisioned`.
- **There is no budget that a team shares.** Every budget counts one person, and `spendAlerts` watches the total.
- **Spend isn't imported.** Budgets start at zero on the day of the switch. Switch on the first day of a window if a second budget in the same month matters to you, or put lower limits for the people who are close to theirs into the CSV file for that month.

## What isn't equal yet

- **There are no automatic models.** LiteLLM's complexity router picks a model by scoring the prompt text. The gateway has nothing like it yet, because a router that picks badly is worse than none. To keep a name such as `claude-auto` working, answer it with one model in a `serve` rule of the models policy.
- **Cache points for native Anthropic requests are off by default.** LiteLLM's `enable_anthropic_prompt_caching` adds them. Claude Code sets its own, and requests the gateway translates to Claude get them, so this only matters for scripts that call `/v1/messages` without `cache_control`. For those, set [`promptCache.inject`](../../reference/configuration.md#upstreams) on the upstream or the model.
- **A dedicated Oracle endpoint goes through the Responses API.** Oracle documents the endpoint's OCID as `model` for that API only, so the example lists the model with `formats: [responses]` and the gateway translates other clients.
- **Grok models without reasoning reject `reasoning_effort`.** The example translation policy drops `reasoning_effort` and `reasoning.effort` for both Oracle upstreams. Narrow the rule with `model.name like "grok-*"` if only some of your models there refuse it.
- **Oracle still needs a user's signing key.** It is the one static credential in the example.
- **Datadog gets OTLP, not LiteLLM's integration.** The gateway sends traces and metrics over OTLP without prompts. Datadog's LLM view expects the fields of LiteLLM's own integration, so build its dashboards on the gateway's [metrics](../../reference/metrics-and-settings.md) instead.
- **No response cache.** If your LiteLLM has its cache switched on for no call types, which is common for coding agents, nothing changes in practice.

## Switch over

1. Copy `docs/config.example.yaml`, fill in your accounts and run `aigw config validate`. It lists the groups your rules use, which you compare with the app roles of your identity provider. [Add providers and models](../configure/providers-and-models.md) explains the parts of the file.
1. Port your guardrails and run `aigw policy test`.
1. Deploy the gateway next to LiteLLM, as in [Deploy on Google Cloud](google-cloud.md). For a first look with real traffic, [Run a trial beside your gateway](trial.md) is the smaller step: one service that takes over LiteLLM's sign-in at the providers and can be removed again.
1. Point one client at it and work through [Connect your coding agents](../use/connect.md).
1. Move users in groups. Where a setup tool writes the client configuration, check it against [what clients lose](#what-clients-lose) first: a tool that only lists models and writes addresses moves with a new address, and one that also reads spend or manages keys needs a release that uses the gateway's API, or `aigw setup` in its place. LiteLLM keeps running until the last group has moved.

Budgets start at zero on the day of the switch, as [Budgets and groups](#budgets-and-groups) describes.
[Go live](go-live.md) puts these steps in order, with a check after each.
