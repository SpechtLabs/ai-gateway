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

Answers carry `X-Aigw-Request-Id`, which is also in the log, and one `X-Aigw-Budget` for each budget that applies:

```text
X-Aigw-Request-Id: 019b76da-a800-79dd-84e4-61268c8034f5
X-Aigw-Budget: weekly; remaining=12.40; limit=150.00; resets=2026-12-21T23:00:00Z
```

Errors come in the format of the API that was called, so a client shows the gateway's message as it would show the provider's.
A refusal for a used-up budget is a 429 with `X-Should-Retry: false`, because waiting a few seconds doesn't help; a 429 for a full quota or too many open requests has `Retry-After`.
[Troubleshooting](../guides/troubleshooting.md) lists every status with its messages.

## What the gateway changes

A request in the format of its provider reaches the provider as the client wrote it, and so does the answer on the way back.
The gateway reads both and edits bytes in place; it never decodes a body and writes it again.
Fields, content block types, tool types and events it has never heard of therefore pass through, and a new beta of a provider needs no new release.

| Part | Passed on | Changed |
|---|---|---|
| Request body | Every byte, including spacing and unknown fields | `model` gets the provider's name. Parameters listed in `dropParams` are removed. Requests to OpenAI formats get `store: false` |
| Request headers | `Anthropic-Version` and every `Anthropic-Beta` | Everything else stays at the gateway, your token above all |
| Answer headers | All of them | `Content-Length` |
| Stream | Every event, comment and line end, sent on as it arrives | Encrypted reasoning is sealed if `sealing` is on, so that it can move to another provider |

The gateway reads the token usage out of `message_start` and `message_delta` while the stream passes; it doesn't hold the stream back for it.
A stream reaches the client in the pieces the provider sent. Only a piece that ends in the middle of a line waits for the rest of that line.

A provider can fail after it started to answer, with status 200 and an `error` event inside the stream.
The client gets that event unchanged. The gateway records the request as failed with status 502, and counts it in `aigw_upstream_errors_total` with a `kind` that starts with `stream_`.

A request in another format than its provider's is translated, which keeps what both formats can say and reports the rest in the usage event.

Models under `retention: none` are the exception to passing unknown fields on: there the gateway refuses request fields and tool types it doesn't know to work with zero data retention.
After you have checked a new one with the provider, name it in `allow` of the data policy.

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
| `GET /api/v1/usage/summary` | user | Totals by `user`, `group`, `model`, `upstream`, `client`, `session`, `day` or `hour`, with the time spent, the failures a provider caused and the requests that needed a second provider. `top=N` keeps the N most expensive values of the first dimension and adds the rest up in rows whose key for it is empty |
| `GET /api/v1/sessions`, `/sessions/{id}` | user | Conversations and their cost |
| `GET /api/v1/filter/properties` | user | The names and types a filter expression can use, for the search field of the web UI and for `aigw usage get` |
| `GET /api/v1/users`, `/users/{id}`, `/users/{id}/budgets` | viewer | People and their budgets |
| `GET /api/v1/upstreams` | viewer | Health, quota and retention proof of each upstream |
| `GET /api/v1/health` | viewer | How the providers did over a span of time, and [whose failure each failed request was](#whose-failure-it-was) |
| `GET /api/v1/config` | viewer | The active configuration, without secrets |
| `GET /api/v1/grants`, `/audit`, `/shadow/reports` | viewer | Extra budgets, the audit log and shadow reports |
| `POST` and `DELETE /api/v1/users/{id}/block` | admin | Blocks and unblocks a user |
| `POST /api/v1/grants`, `DELETE /api/v1/grants/{id}` | admin | Adds and revokes an extra budget |
| `POST /api/v1/shadow/runs`, `DELETE /api/v1/shadow/runs/{id}` | admin | Starts and stops a shadow run |

## Whose failure it was

Every usage event of a failed request has a `side`, and every event lists the calls to providers it took in `tried`.
The gateway decides the side from the status the client got and the short code in `error`:

| `side` | Means | Codes |
|---|---|---|
| `provider` | A provider didn't answer, was too busy, answered with its own error or broke off mid-answer | `upstream_server_error`, `upstream_timeout`, `upstream_rate_limit`, `upstream_408`, `upstream_429`, `upstream_5xx`, `upstream_stream_…` |
| `gateway` | An error inside the gateway, or a provider refused the gateway's own login | `upstream_auth`, `refused_5xx` |
| `rule` | The gateway said no as it was set up to | `refused_403`, `refused_429`, `budget` |
| `request` | The program sent something no provider accepts, or it hung up | `upstream_400`, `upstream_413` and other `upstream_4xx`, `refused_400`, status 499 |

Each entry of `tried` has the `upstream`, the `status` it answered with, the `millis` until its first byte or its failure, and a `kind` when the call failed: `rate_limit`, `server_error`, `timeout`, `auth`, or `stream` for an answer that began and broke off.
`upstream` on the event is the last provider that was called, and empty when the gateway ended the request before it called one.
The filter knows `side`, `error_code` and `tried`, so `side == "provider" && "bedrock" in tried` finds the requests behind a number.

A request the gateway refuses before it starts leaves no usage event: no sign-in, an unknown model, a used-up budget, too many requests at once.
Those are counted in `aigw_requests_refused_total` by status and reason.

`GET /api/v1/health?from=&to=&stepSeconds=` adds the events up, for every step and provider:

- `requests` that ended there and `failed` by side,
- `attempts`, `failedAttempts` by kind, and `rescued`: failed calls whose request was answered after all,
- `firstByteP50Millis` and `firstByteP95Millis` of the calls that were answered.

It also returns `failovers`, which counts by model the requests that went from one provider to another with the time they lost, and `breaks`: every time the circuit breaker took a model out at a provider, with the failure that did it, what the provider said and a request ID to look up.
Without a time it covers the last 24 hours.
A span is at most 31 days, `stepSeconds` is in whole minutes up to a day, and a span has at most 1,500 steps.
The numbers start with the version that records them and leave with the events after `store.keepEvents`.

## Poll for usage

Pass the `nextCursor` of one answer as the `cursor` of the next.
Each event arrives once for a cursor, so save the cursor together with what you did with the events.
In Go, `Poll` in `pkg/client/usage` does this for you.
