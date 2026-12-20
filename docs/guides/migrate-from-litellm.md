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

A client that works with LiteLLM needs a new address and nothing else, as long as it signs in with a token of your identity provider.

- The same model names. `docs/config.example.yaml` offers every name of the LiteLLM configuration it was written from, the two aliases and the two automatic models included.
- The same paths, with and without `/v1`: `/v1/messages`, `/messages`, `/v1/responses`, `/responses`, `/v1/chat/completions`, `/chat/completions`, `/v1/models` and `/models`.
- The model lists that setup tools read: `GET /model/info`, `GET /v1/model/info` and `GET /model_group/info`. Prices are per token and sizes are called `max_input_tokens` and `max_output_tokens`, as in LiteLLM.
- Your own keys in `model_info`. Whatever you write under `metadata` of a model appears there unchanged.
- The release tag of a setup tool. A tag such as `acme-2026.11.0` in `X-Litellm-Tags` counts as the tool `acme` in version `2026.11.0`, so a rule about old releases keeps working without a new release of the tool.

```yaml
models:
  - name: claude-sonnet-5-5
    displayName: Claude Sonnet 5.5
    metadata:
      acme: { clients: [claude, codex], priority: 355 }   # shows up as model_info.acme
```

## What clients lose

- Virtual keys. The gateway accepts tokens of your identity provider and of GitHub Actions, and nothing else. A request with an `sk-` key gets a 401 that says API keys don't work here.
- LiteLLM's management API: keys, teams, users, spend logs and `/public/model_hub`. Usage and budgets are in [the gateway's own API](../reference/api.md) and in the web UI.
- Stored responses. `previous_response_id`, `background` and `service_tier` other than the default are refused with a message that names the alternative.
- Other fields in the model lists. The gateway fills the fields named above. A tool that reads `litellm_params` gets the model name there and nothing about the upstream.

Check which paths your setup tool calls before the switch.
This list comes from LiteLLM's documentation, because the tool itself wasn't available for a test.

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

```sigil
policy gateway.request: GatewayRequest@1

let agent = request.headers["user-agent"]

when agent like "badclient/*" or request.headers has "x-badclient-session-id" {
  deny(reason: client_blocked, message: "This gateway doesn't serve BadClient.")
}

when setup.tool == "acme" and older_than(setup.version, "2026.11.0") {
  deny(reason: setup_too_old, message: "Run `acme update`, then start a new session.")
}

when client.name in ["codex", "opencode"] and setup.tool != "acme" {
  flag(reason: not_configured, message: "Run `acme client configure all`.")
}
```

`flag` lets the request through and records what a `deny` would have said, so you can watch a rule before it refuses anyone.
Write a case for each rule in `main_test.yaml` and run both commands before you deploy.

```bash
aigw policy check policies
aigw policy test policies
```

A guardrail that refuses virtual keys has no counterpart, because the gateway has none.

## What isn't equal yet

- **Automatic models pick by simpler facts.** LiteLLM's complexity router scores the prompt text. The gateway looks at the size of the first request, whether it offers tools, and the effort the client asks for. Both keep one model for the whole session.
- **No cache points are added to native Anthropic requests.** LiteLLM's `enable_anthropic_prompt_caching` adds them. Claude Code sets its own, and requests the gateway translates to Claude get them, so this only matters for scripts that call `/v1/messages` without `cache_control`.
- **A dedicated Oracle endpoint goes through the Responses API.** Oracle documents the endpoint's OCID as `model` for that API only, so the example lists the model with `formats: [responses]` and the gateway translates other clients. Nobody has tried it against Oracle.
- **Grok models without reasoning reject `reasoning_effort`.** Add `dropParams: [{ models: ["grok-*"], params: ["reasoning_effort"] }]` to the Oracle upstream, with the patterns of your non-reasoning models.
- **Oracle still needs a user's signing key.** It is the one static credential in the example.
- **Datadog's LLM view is unproven.** The gateway sends traces and metrics over OTLP without prompts. Whether Datadog shows them like LiteLLM's own integration is an open question in the plan (S14).
- **No response cache.** The LiteLLM configuration this was written from had it switched on for no call types, so nothing changes in practice.

## Switch over

1. Copy `docs/config.example.yaml`, fill in your accounts and run `aigw config validate`. It lists the groups your rules use, which you compare with the app roles of your identity provider. [Write the configuration](configure.md) explains the parts of the file.
1. Port your guardrails and run `aigw policy test`.
1. Deploy the gateway next to LiteLLM, as in [Deploy on Google Cloud](deploy-google-cloud.md).
1. Point one client at it and work through [Connect a client](../getting-started/connect-a-client.md).
1. Move users in groups by changing the address their setup tool writes. LiteLLM keeps running until the last group has moved.

Budgets start at zero on the day of the switch, because spend in LiteLLM's database isn't imported.
