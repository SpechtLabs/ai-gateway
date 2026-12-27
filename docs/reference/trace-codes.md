---
title: Trace codes
icon: mdi:map-marker-path
---

Every request that started keeps a trace of its way, and every reason in a trace is one of the codes on this page.
[How a request travels](../understanding/request-path.md#why-a-request-went-where-it-went) explains what a trace is for.

## Where a trace is read

| Source | Returns |
|---|---|
| `GET /api/v1/usage/events/{id}/decision` | The trace of one request, with the `requestId` of the usage event as the ID. For a request the gateway refused before it started, the record of the refusal under the request ID of `X-Aigw-Request-Id` |
| `GET /api/v1/refusals` | The records of refused requests, the newest first. A person gets their own, and the viewer and admin roles get everybody's or one person's with `user` |
| `aigw usage explain <request ID>` | The same trace on the command line |
| `aigw usage refusals` | The same list on the command line |

Everybody may open their own requests, and the viewer and admin roles every request.
[API](api.md#usage-and-administration) and [Commands](commands.md) list the parameters.

## The fields of a trace

These are the fields of the answer of `GET /api/v1/usage/events/{id}/decision`.

| Field | Holds | Bound |
|---|---|---|
| `requestedModel` | The name the program sent | |
| `model` | The model behind it | |
| `renamed` | How the name became the model. Missing when the program sent the model's own name | |
| `allowed` | What let the person use the model | |
| `routed` | Which rule gave the providers and their order. Missing when no rule routes the model | |
| `candidates` | The providers of the model in the order of its route, each with `upstream`, `runsAs`, `outcome` and `reason` | 12 |
| `attempts` | The calls to providers in order, each with `upstream`, `modelId`, `endpoint`, `format`, `status`, `error`, `firstByteMillis`, `durationMillis`, `providerRequestId` and `next` | 16 |
| `changes` | What the gateway changed about the request or the answer | 24 |
| `budgets` | The budgets the request was held against, each with `name`, `reservedMicros` and `settledMicros` in millionths of a US dollar | 8 |
| `refused` | Why the gateway refused the request, where it did | |
| `status`, `error` | The HTTP status and the error code of a request that was refused before it started | |
| `zeroRetention` | `true` when a rule said that nobody may store the request | |

The `outcome` of a candidate is `called` for a provider that got at least one call, `skipped` for one that was ruled out, and `unused` for one that was never needed.
The `error` of an attempt is how the call failed: `rate_limit`, `server_error`, `timeout`, `auth`, or `stream` for an answer that broke off.

A reason has two fields: `code`, which is one of the codes below and never changes its meaning, and `sentence`, which says the same to people with the facts the decision was made on, such as the tokens a quota was at.
The wording of a sentence can change.
The tables show each sentence in its general form.

## How the name became a model

In `renamed`.

| Code | What it says |
| --- | --- |
| `alias` | A rule answers the name with another model. |
| `alias_session` | The session keeps the model its name stood for when it started. |

## What let the person use it

In `allowed`.

| Code | What it says |
| --- | --- |
| `grant_rule` | A rule of the policy about access grants a model group that covers the model. |

## Which rule routed it

In `routed`.

| Code | What it says |
| --- | --- |
| `route_rule` | A rule of the policy about models says where the model runs, and in which order. |

## Why a provider was left out

In the `reason` of a candidate with the outcome `skipped` or `unused`.

| Code | What it says |
| --- | --- |
| `upstream_unavailable` | The gateway can't use this upstream right now: it has no credential or no client for it. |
| `residency` | The data has to stay in a region, and this upstream is somewhere else. |
| `retention_unproven` | Nothing proves the retention the request needs for this upstream right now. |
| `format_not_offered` | It can't take a request in this format. |
| `translation_not_allowed` | No rule of the policy about translation lets the request's format reach it. |
| `model_not_offered` | It doesn't offer a further model the request names. |
| `quota_full` | Its quota is used up to the mark at which it takes no more. |
| `breaker_open` | It is out after errors. |
| `failed_before` | It failed for this request already. |
| `session_elsewhere` | The session runs at another upstream, which comes first for it. |
| `not_needed` | An upstream before it answered. |

## Why a provider was called

In the `reason` of a candidate with the outcome `called`.

| Code | What it says |
| --- | --- |
| `first_in_order` | It is the first upstream in order. |
| `session` | The session runs here, and moving it would lose the provider's cache. |
| `reads_content` | It can read the encrypted content of the request. |
| `quota_overflow` | The quota of the upstreams before it is used up. |
| `next_in_order` | It is the first upstream in order that isn't out. |
| `last_resort` | Every upstream is out after errors, and this one comes back first. Trying it beats refusing. |
| `failover` | The request moved here after another upstream failed. |

## What followed a call

In the `next` of an attempt.

| Code | What it says |
| --- | --- |
| `retry` | The same upstream was called again. |
| `reconvert` | The upstream refused encrypted content, so it was called again with all of it converted. |
| `simplified` | The upstream refused a part of the request, so it was called again without what only some providers take. |
| `moved_refused` | The upstream refused something another one may take, so the request moved there. |
| `moved` | The request moved to another upstream. |
| `stopped_final` | Another upstream would have answered the same, so the request ended here. |
| `stopped_no_failover` | This upstream has `failover: off`, so its answer went to the client as it was. |
| `stopped_nowhere` | No other upstream was left. |
| `client_left` | The client hung up. |

## What the gateway changed

In `changes`.

| Code | What it says |
| --- | --- |
| `translated` | The request was translated into the format of the upstream, and the answer back. |
| `parameter_dropped` | A parameter was left out, because the upstream rejects it. |
| `betas_dropped` | Betas were left out, because the upstream doesn't know them. |
| `betas_moved` | Betas went into the body, where the upstream reads them. |
| `cache_points_added` | Cache points were added. |
| `default_max_output` | An output limit was set, because the upstream's format needs one. |
| `web_search_intercepted` | The gateway ran the web searches itself, because the upstream has no web search. |
| `web_search_only` | The client asked for web searches only. No upstream was needed. |
| `reasoning_opened` | Sealed reasoning was opened or replaced, because the upstream could not have read it. |
| `reasoning_sealed` | The reasoning in the answer was sealed, so that only this person's later requests can use it. |
| `secret_redacted` | A secret in the request was replaced before it left. |
| `state_unavailable` | The shared state did not answer, so this replica decided by itself. |

## Why the gateway refused it

In `refused`.

| Code | What it says |
| --- | --- |
| `refused_model_access` | No rule of the policy about access grants the person a model group with the model. |
| `refused_policy` | A rule of the request policy refused it. |
| `refused_budget` | A budget is used up. |
| `refused_budget_model` | A budget has nothing for this model. |
| `refused_blocked` | An administrator blocked the account. |
| `refused_deactivated` | The identity provider disabled or removed the account. |
| `refused_not_provisioned` | The identity provider hasn't assigned the account to the gateway. |
| `refused_concurrency` | The person had too many requests running at once. |
| `refused_quota_full` | Every upstream of the model was at its quota. |
| `refused_no_upstream` | No upstream may serve this request, and each one says why. |
| `refused_secret` | The request held a secret, and the gateway is set to refuse those. |
| `refused_other` | The gateway refused the request. |

## The record of a refused request

A request that the gateway refused before it started has no usage event.
It keeps a record with `refused`, `renamed`, and for a request no provider may serve, `candidates`.

| Property | Value |
|---|---|
| Kept for | `store.keepRefusals`, 30 days by default |
| Written for | Refusals of a caller the gateway knows. A request without a valid token leaves none |
| Limit | The first six refusals of a person in each minute at each replica. The rest are counted |
| `more` of an entry in `GET /api/v1/refusals` | The number of refusals that followed it in the same minute and got no record |
| `notListed` of the list | The sum of `more` over the whole time asked for |

The count of a minute arrives after the minute has ended, so the newest entry can be short of it for up to a minute.
The metric `aigw_refusal_records_dropped_total` counts the records that never reached Redis.
