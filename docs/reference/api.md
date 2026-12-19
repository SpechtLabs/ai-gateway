---
title: API
order: 30
icon: mdi:api
---

Every request needs `Authorization: Bearer <token>` with a token from a configured issuer.
There are no API keys.

## Inference

The role `serve` answers these on port 8080.
The bodies are those of the original APIs, so their SDKs work unchanged.

| Address | Format |
|---|---|
| `POST /v1/messages` | Anthropic Messages |
| `POST /v1/messages/count_tokens` | Anthropic token counting |
| `POST /v1/responses` | OpenAI Responses |
| `POST /v1/responses/compact` | OpenAI compaction |
| `POST /v1/chat/completions` | OpenAI Chat Completions |
| `POST /v1/systemone` | System One decisions |
| `GET /v1/models` | The models you may use, in the shape the caller reads: Anthropic's, OpenAI's, or with `client_version` in the query the catalog of Codex. The OpenAI shape also has `context_window`, `max_output_tokens` and `pricing` in US dollars per million tokens, where the gateway knows them |
| `GET /.well-known/ai-gateway` | Without a sign-in: the gateway's address and how to sign in. Nothing else |
| `GET /model/info`, `GET /model_group/info` | The same models in LiteLLM's two list formats |

Every address also answers without `/v1`, as LiteLLM does.
[Move over from LiteLLM](../guides/migrate-from-litellm.md) lists what else a client of LiteLLM keeps.

Which models exist is only for people who signed in.
Every list above answers 401 without a token, and the document under `/.well-known` names no model, format or version.

Answers carry `X-Aigw-Request-Id`, which is also in the log, and one `X-Aigw-Budget` for each budget that applies.

## Usage and administration

The role `admin` answers these on port 8082, and serves the web UI under `/ui/`.
A proxy can put both roles behind one address: send `/ui/`, `/api/` and `/auth/` to `admin` and everything else to `serve`.
Without a role you see your own usage, a viewer sees everyone's, and only an admin changes things.

| Address | Least role | Returns or does |
|---|---|---|
| `GET /api/v1/me` | user | Who you are |
| `GET /api/v1/budgets/me` | user | What is left of your budgets |
| `GET /api/v1/models` | user | The models you may use, with price, limits and the providers in the order they are tried. `?all=true` adds the ones you may not use, with the groups that may. Viewers also see quota and the provider's own model ID |
| `GET /api/v1/connect` | user | What a program needs to use the gateway: addresses, sign-in, formats and version |
| `GET /api/v1/usage/events` | user | Single requests, for polling |
| `GET /api/v1/usage/summary` | user | Totals by `user`, `group`, `model`, `upstream`, `client`, `session`, `day` or `hour`, with the time spent |
| `GET /api/v1/sessions`, `/sessions/{id}` | user | Conversations and their cost |
| `GET /api/v1/users`, `/users/{id}`, `/users/{id}/budgets` | viewer | People and their budgets |
| `GET /api/v1/upstreams` | viewer | Health, quota and retention proof of each upstream |
| `GET /api/v1/config` | viewer | The active configuration, without secrets |
| `GET /api/v1/grants`, `/audit`, `/shadow/reports` | viewer | Extra budgets, the audit log and shadow reports |
| `POST` and `DELETE /api/v1/users/{id}/block` | admin | Blocks and unblocks a user |
| `POST /api/v1/grants`, `DELETE /api/v1/grants/{id}` | admin | Adds and revokes an extra budget |
| `POST /api/v1/shadow/runs`, `DELETE /api/v1/shadow/runs/{id}` | admin | Starts and stops a shadow run |

## Poll for usage

Pass the `nextCursor` of one answer as the `cursor` of the next.
Each event arrives once for a cursor, so save the cursor together with what you did with the events.
In Go, `Poll` in `pkg/client/usage` does this for you.
