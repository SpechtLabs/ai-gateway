---
title: Troubleshooting
order: 50
icon: mdi:stethoscope
---

This page is ordered by what you see: the status code first, then the message.
The messages are the gateway's own, word for word, with `<...>` where a name goes.

## Try this first

Every answer of the gateway has the header `X-Aigw-Request-Id`, and every error body repeats it as `request_id` where the format has such a field.
With that ID an operator finds the request in one search:

```bash
# Kubernetes
kubectl -n aigw logs -l app.kubernetes.io/component=serve --since=1h | grep 019b76da-a800-79dd-84e4-61268c8034f5
# the local stack
docker compose -f deploy/compose.yaml logs serve | grep 019b76da-a800-79dd-84e4-61268c8034f5
```

The log has one line per request, with the user, the model, the upstream and the status, and never the prompt.
If you are the person whose request failed, read the message: it says what to do, and it is the same text your coding agent shows.

Then ask who refused.
The gateway answers before any provider is called for most of this page, and it says so in the metric `aigw_requests_refused_total`.
A provider's own error passes through with the provider's status and body, and counts in `aigw_upstream_errors_total`.

| You see | Jump to |
|---|---|
| A coding agent that asks you to sign in, or status 401 | [401](#status-401-not-signed-in) |
| "doesn't have access", "blocked", "zero data retention", a secret | [403](#status-403-refused-by-a-rule) |
| "budget", "too many requests", "quota" | [429](#status-429-budget-or-limit) |
| "not supported here", "has no `model`" | [400](#status-400-the-request-is-refused-as-written) |
| "didn't answer", "broke off" | [502 and 504](#status-502-and-504-the-provider-failed) |
| "busy", "can't check your budget", "No provider is available" | [503](#status-503-the-gateway-cannot-decide-right-now) |
| An answer that stops in the middle | [Errors inside a stream](#errors-inside-a-stream) |
| `aigw login` or `aigw setup` fails | [The command line](#the-command-line) |
| A model is missing from the picker | [Models that are missing from the list](#models-that-are-missing-from-the-list) |

## Error codes

Every error the gateway answers with has a code in the header `X-Aigw-Error`, and in the body as `error.aigw_code` wherever the body is the gateway's own.
The codes are for programs and keep their meaning; the messages are for people and can be reworded.
The fields that clients of Anthropic and OpenAI already read, `error.type` and `error.code`, keep the values those clients expect.

| Code | Status | Means | Section |
|---|---|---|---|
| `sign_in_required` | 401 | No token, or one that is expired or not for this gateway | [401](#status-401-not-signed-in) |
| `sign_in_unavailable` | 503 | The identity provider can't be reached to check the token | [503](#status-503-the-gateway-cannot-decide-right-now) |
| `wrong_address` | 421 | The request went to a host name that takes none | [401](#status-401-not-signed-in) |
| `unknown_endpoint` | 404 | The path isn't one the gateway serves | [400](#status-400-the-request-is-refused-as-written) |
| `invalid_request` | 400 | The body can't be read: no JSON, no `model`, too deeply nested | [400](#status-400-the-request-is-refused-as-written) |
| `unsupported_encoding` | 415 | The body is compressed | [400](#status-400-the-request-is-refused-as-written) |
| `request_too_large` | 413 | The body is above `limits.maxBodyBytes` | [400](#status-400-the-request-is-refused-as-written) |
| `unsupported_request` | 400 | The request can't be put into the format of any provider of the model | [400](#status-400-the-request-is-refused-as-written) |
| `unsupported_by_model` | 400 | No provider offers the model in the format the request came in | [400](#status-400-the-request-is-refused-as-written) |
| `retention_feature` | 400 | Zero data retention is required, and the request uses a feature that isn't known to work with it | [403](#status-403-refused-by-a-rule) |
| `unknown_model` | 404 | The model isn't configured | [400](#status-400-the-request-is-refused-as-written) |
| `model_not_allowed` | 403 | The person's groups don't include the model | [403](#status-403-refused-by-a-rule) |
| `retention_unproven` | 403 | The model requires zero data retention and no provider confirms it right now | [403](#status-403-refused-by-a-rule) |
| `policy_denied` | 403 | The organization's policy refused the request | [403](#status-403-refused-by-a-rule) |
| `secret_in_prompt` | 403 | The prompt contains a secret | [403](#status-403-refused-by-a-rule) |
| `account_blocked` | 403 | An admin blocked the account | [403](#status-403-refused-by-a-rule) |
| `account_deactivated` | 403 | The identity provider disabled or deleted the account. A new token doesn't help | [403](#status-403-refused-by-a-rule) |
| `account_not_provisioned` | 403 | The token is valid, the identity provider never sent this account, and the gateway lets in only accounts it sent | [403](#status-403-refused-by-a-rule) |
| `budget_exhausted` | 429 | A budget is used up. Trying again before it starts over is pointless | [429](#status-429-budget-or-limit) |
| `budget_excludes_model` | 429 | The person's budget for this model is zero | [429](#status-429-budget-or-limit) |
| `too_many_requests` | 429 | The person has too many requests running at once | [429](#status-429-budget-or-limit) |
| `quota_full` | 429 | Everyone together used up the model's quota for the moment | [429](#status-429-budget-or-limit) |
| `upstream_error` | the provider's | The body is the provider's own error, passed on. Only the header has this code | [429](#a-429-in-the-words-of-the-provider) |
| `upstream_failed` | 502 | Every provider of the route failed | [502 and 504](#status-502-and-504-the-provider-failed) |
| `upstream_timeout` | 504 | The last provider sent no first byte in time | [502 and 504](#status-502-and-504-the-provider-failed) |
| `upstream_auth` | 502 | A provider refused the gateway's own login | [502 and 504](#status-502-and-504-the-provider-failed) |
| `upstream_broke_off` | 502, or inside a stream | The provider's answer ended early | [Errors inside a stream](#errors-inside-a-stream) |
| `answer_untranslated` | 502 | The gateway couldn't put the answer into the client's format, which is a bug | [502 and 504](#status-502-and-504-the-provider-failed) |
| `no_provider` | 503 | Every provider of the model is ruled out right now | [503](#status-503-the-gateway-cannot-decide-right-now) |
| `policy_unavailable` | 503 | The policy could not be evaluated, so nothing goes ahead | [503](#status-503-the-gateway-cannot-decide-right-now) |
| `state_unavailable` | 503 | The gateway can't check budgets | [503](#status-503-the-gateway-cannot-decide-right-now) |
| `gateway_busy` | 503 | The replica has no memory left for another request body | [503](#status-503-the-gateway-cannot-decide-right-now) |
| `gateway_error` | 5xx | Any other failure inside the gateway | [503](#status-503-the-gateway-cannot-decide-right-now) |

A stream that the gateway translates between formats ends with the provider's error in the client's format, and that event has no code.

## Status 401: not signed in

The gateway accepts tokens of the configured issuers and nothing else.

| Message | Cause | Do this |
|---|---|---|
| `You are not signed in.` | The request has neither `Authorization: Bearer` nor `X-Api-Key` | Run `aigw login <gateway>`, then `aigw setup` |
| `The credential is not a JWT. ... API keys don't work here.` | The program sent an API key, such as one that starts with `sk-` | Remove the key from the program's settings and let it run `aigw token` |
| `Your token expired at <time>.` | The program kept a token for too long | Run `aigw token` once to see whether the session still works. In Claude Code the helper's lifetime has to stay below the token's: `aigw setup` writes 50 seconds |
| `Your token is older than <duration>.` | The token is still valid at the issuer, but older than `maxTokenAge` of the issuer in the configuration | Get a new one with `aigw token` |
| `Tokens from "<issuer>" are not accepted here.` | The token comes from an issuer that isn't in `auth.issuers` | Sign in with `aigw login <gateway>`, which asks this gateway where to sign in |
| `Your token was issued for another application.` | The `aud` claim matches none of the issuer's `audiences` | Operator: add the client ID of the app people sign in with to `audiences` |
| `Your token has no claim "<name>".` | The issuer doesn't put the `userClaim` into this kind of token | Operator: pick a claim that exists, or set `auth.cli.token: id` for issuers whose access tokens are not JWTs |
| `Your token has the wrong value in the claim "<name>".` | A claim under `match` differs | Operator: compare `match` with a decoded token |
| `Your token could not be verified.` | A bad signature, or keys the gateway doesn't know | Operator: the log line `token refused` has the `cause` |

For every refused token the role `serve` writes a line with the message `token refused` and the cause.
It names claims and addresses, never the token.

## Status 403: refused by a rule

Clients don't retry a 403, and the gateway adds `X-Should-Retry: false`.

### `Your account doesn't have access to "<model>". You can use <models>.`

No rule of the access policy gives the person a model group with this model.
The message lists what they can use.
If they should have it, add a rule for their group; if the group is right and the model is in a group under `restrictedModelGroups`, the rule has to name that model group.
`aigw policy eval --policy gateway.access` with the person's groups as the input shows which rules apply to them.
If everyone gets this for every model, the gateway runs without the setting `policies`, or its tree has no policy of the kind `GatewayAccess`.
`aigw models get` shows who may use each model.

A changed app role at the identity provider arrives with the person's next token, so it can take as long as a token lives.
A changed membership of a SCIM group arrives when the identity provider sends it, for Entra within about 40 minutes, and then applies within seconds.
If the person had the model yesterday, look for `scim.group.rename` in the audit log: a rule that names a group by its display name stops matching when the group gets another name.

### `"<model>" requires zero data retention, and no provider confirms it right now. Your prompt was not sent.`

A route or a `require` rule asks for `retention: none`, and no upstream of the model's route has a valid proof.
The worker asks each provider what it stores, once a minute, and a proof is good for ten minutes.

1. Look at `aigw_proof_valid` by `upstream`, or at **Upstreams** in the web UI.
1. If it is 0, the provider reports a setting that stores data. The worker's log line `an upstream could not be asked what it keeps` or the upstream's page says which.
1. If no worker runs, every proof expires after ten minutes. Start the workers.

The gateway never sends such a request to another model or to an upstream without proof.
[What is logged and what never is](../understanding/data.md#zero-data-retention) explains why.

### `account_deactivated`

The identity provider disabled or deleted the account and told the gateway by SCIM.
A new token doesn't help, so the client isn't asked to sign in again.
The audit log has the entry, `scim.user.deactivate` or `scim.user.delete`, with the time and the SCIM client.
Enable or assign the person again in the identity provider; the gateway lets them in as soon as the identity provider tells it, which Entra does within about 40 minutes, or at once with provisioning on demand.

### `account_not_provisioned`

The token is valid, `auth.users.create` is `provisioned`, and the identity provider never sent this person.
Assign them to the provisioning application, directly or through a group they are a direct member of.
For an application that signs in with client credentials, add its ID to `auth.users.serviceAccounts`.
If this hits everyone, the first provisioning cycle hasn't finished, or the SCIM user's `userName` and `externalId` match neither the token's user claim nor its name claim: [Users and groups](../understanding/users-and-groups.md#one-person-one-user) says what has to be equal.

### `Your account is blocked.`

An admin blocked this person under **Users** in the web UI, or with `POST /api/v1/users/{id}/block`.
Unblocking works at once.

### A message of your own organization

A request policy denied the request.
The text is the `message` of the rule, followed by `The rule's reason is "<reason>".`
The usage event and the log line `request denied by a policy` name the file and line of the rule.
`aigw policy eval` shows why a rule decided what it did for an input you give it.
The rules for requests are in the directory `request` of the policies, those for secrets in `secrets`, and those for the tools of MCP servers in `tool`.

### `Your prompt contains a secret.`

Secret detection runs in `enforce` mode and the policy blocks this detector.
The second sentence names the detector and the field: `The gateway found something that looks like "private-key" in ...`.
Remove the secret from the conversation, and rotate it, because it already sits in the history of the coding agent.

## Status 429: budget or limit

### `Your budget "<name>" is used up ($<spent> of $<limit>). It starts over in <time>, on <day>.`

The person spent their limit in this window.
The day and time are in the budget's own `window.timezone`, such as `Monday at 00:00 CET`, and in UTC for a budget without one.
Amounts below one cent show four decimals.
The answer has `X-Should-Retry: false`, since waiting a few seconds changes nothing.
Every answer, also a successful one, carries the state of each budget:

```text
X-Aigw-Budget: weekly; remaining=12.40; limit=150.00; resets=2026-12-21T23:00:00Z
```

An admin can grant extra dollars until the window ends, under **Grants** in the web UI.
For a lasting change, raise the limit in `budgets` or in the limits file.
[How budgets are counted](../understanding/budgets.md) explains which limit applies to whom.

### `Your budget "<name>" doesn't allow "<model>".`

The person's limit in a budget for this model group is `0`.
That is how a budget closes a set of models for someone.

### `You have too many requests running at once.`

More than `server.maxConcurrentPerUser` requests of one person are in flight, 20 by default.
The answer has `Retry-After: 2`.
A coding agent with many sub-agents reaches this; so does a script without a limit of its own.

### `Everyone together has used up the quota of "<model>" for the moment.`

Every upstream of the model is at its tokens-per-minute quota.
`Retry-After` says when tokens become free.
`aigw_quota_used_ratio` shows each pool; raise the quota at the provider, or add a step to the route of the model.

### A 429 in the words of the provider

If the body doesn't read like the messages above, the provider sent it, and the gateway had no other upstream to try.
`aigw_upstream_errors_total{kind="rate_limit"}` counts these by upstream.

## Status 400: the request is refused as written

The gateway refuses what it can't serve correctly; it doesn't drop a meaningful field without saying so.
These are final, and no other upstream would answer differently.

| Message starts with | Cause | Do this |
|---|---|---|
| ``The request has no `model`.`` | The body lacks the field | Set `model` to a name from `GET /v1/models` |
| `` `previous_response_id` is not supported here`` | Stored responses live at one provider only | Send the whole conversation in `input` |
| `Background responses are not supported here` | The provider would have to store them | Remove `background` |
| `The service tier "<tier>" is not supported here.` | The gateway has no price for it | Leave `service_tier` out, in Codex by turning off fast mode |
| `Fast mode is not supported here.` | The same, for Anthropic's format | Turn it off, in Claude Code with `/fast` |
| `The hosted tool "<type>" is not supported here` | The gateway has no price for it | Remove it from `tools` |
| `Web search isn't available for "<model>" here.` | The upstream has no web search and none is configured, or the model needs zero data retention and the search service stores queries | Turn web search off or use another model |
| `"<model>" can't do this: no provider offers it in the format "<format>".` | No upstream of the model has this API and no translation exists, as for System One | Use another model for it |
| `This model is reached through another API format, which has no equivalent for <feature>.` | The request is translated, and the feature would be lost | Remove the feature, or use a model that speaks your client's format |
| `Zero data retention is required here, and the request uses features that aren't known to work with it: <names>.` | A field or tool type the gateway doesn't know under `retention: none` | Turn the feature off. An operator who has checked it with the provider adds it to `allow` of a `require` rule |
| `The encrypted content was not issued by this gateway.` | The session began at another gateway, such as LiteLLM, and holds a compaction it can't convert | Start a new session |
| `The encrypted content belongs to another user.` | A conversation was copied from someone else's account | Use only sessions of your own account |

A 400 in the provider's own words passes through unchanged, so look it up in the provider's documentation and not on this page.

Three related statuses:

- 404 `The model "<name>" doesn't exist here.` The name is not in `models`, and no rule of the models policy answers it with `serve`. A model that is in `models` and that no rule routes gets a 503 with the code `no_provider`. The message lists the models the person can use.
- 413 `The request is larger than <n> MiB.` Raise `server.maxBodyMiB`, or send a shorter conversation.
- 421 `This address doesn't take requests.` The request reached the gateway under another host name than `server.publicURL`, such as the direct address of a revision. Use the address in the message.

## Status 502 and 504: the provider failed

| Message | Meaning |
|---|---|
| `"<model>" didn't answer.` with 502 | Every upstream of the route failed with a server error, a rate limit or a broken connection |
| `"<model>" didn't answer.` with 504 | The last upstream sent no first byte within its `firstByteTimeout`, or within `failover.timeout` if it sets none |
| `The gateway could not use "<model>".` | A provider refused the gateway's own login. This is the operator's to fix, never the user's |
| `The provider's answer broke off.` | The connection to the provider ended before the answer did |

Look at the log lines `upstream failed`, one per failed call with `upstream`, `kind`, `status` and the provider's own request ID, and `no upstream answered`.
`aigw_upstream_errors_total` by `upstream` and `kind` shows whether one provider or all of them have the problem.

The usage event of such a request lists every call in `tried`, and its `side` is `provider`, or `gateway` for the refused login.
[Tell whose failure it was](operate.md#tell-whose-failure-it-was) shows how to ask for a whole day at once.

For `The gateway could not use`, the `kind` is `auth`.
Check the role, the federated credential or the key of that upstream, and whether the model or deployment in `id` still exists: a 401, 402, 403 or 404 of a provider counts as this kind, because none of them is about the user.

## Why did my request go to another provider

Nothing failed here, and somebody still wants to know: the answer came from a provider they didn't expect, or took a detour.
The gateway keeps the way of every request that started, without anything of the prompt.

```console
$ aigw usage explain 01a2b5c0-21c1-76e9-b712-e46e8de2e9d0
Model:    claude-sonnet-5-5
Allowed:  The rule at access/main.sigil:6 (everyone) grants the models of "general".
Routed:   The rule at models/main.sigil:11 (anthropic_first) says where the model runs, and in which order.

Providers, in the order of the route:
  anthropic  skipped                     The gateway can't use this upstream right now: it has no credential or no client for it.
  vercel     skipped                     The gateway can't use this upstream right now: it has no credential or no client for it.
  mock       called   claude-sonnet-5-5  It is the first upstream in order that isn't out.

Calls:
  1. mock as claude-sonnet-5-5, status 200, done after 0s, provider's ID req_mock_ZVBVVQMZ

Changes:
  The reasoning in the answer was sealed, so that only this person's later requests can use it.

Budgets:
  session  held back $0.0100  charged $0.0007
  weekly   held back $0.0100  charged $0.0007
```

This is a request on the local stack, where only the mock has a credential.
`Allowed` names the rule of the access policy that let the person use the model, and `Routed` the rule of the models policy that says where it runs.
When a rule answered the name with another model, the first lines say so:

```console
$ aigw usage explain 01a2b5c0-21d4-73d2-a60e-524683da5475
Model:      claude-opus-5-5
Asked for:  claude-opus-5
Renamed:    The rule at models/main.sigil:6 (short_name) answers the name with "claude-opus-5-5".
Allowed:    The rule at access/main.sigil:6 (everyone) grants the models of "general".
Routed:     The rule at models/main.sigil:11 (anthropic_first) says where the model runs, and in which order.
```

The request ID is in the response header `X-Aigw-Request-Id`.
The web UI shows the same under **Why it went here** when you open a request, and `GET /api/v1/usage/events/{id}/decision` returns it as JSON.
People see their own requests, viewers and admins everyone's.

Read the list of providers first.
Each one of the route is there in order, as `called`, `skipped` or `unused`, with a reason:

| The reason of the provider you expected | What happened |
|---|---|
| `quota_full` | Its quota was at the mark where it takes no more, so the request overflowed to the next one. The sentence has the numbers |
| `breaker_open` | It was out after errors. [How failover keeps a session alive](../understanding/failover.md) says when it comes back |
| `session_elsewhere` | The session already runs at another provider, and moving it would lose that provider's cache |
| `retention_unproven`, `residency` | A requirement about data, from a route or a `require` rule, ruled it out for this request |
| `format_not_offered`, `model_not_offered`, `upstream_unavailable` | It couldn't have taken this request at all |
| `called`, with `moved` after its call | It was tried and failed, and the request went on. The call has the status and the kind of failure |

[Why a request went where it went](../understanding/request-path.md#why-a-request-went-where-it-went) lists every code.
A request from before the gateway kept its way shows its calls only.

### Why was my request refused

The same command and the same view answer for a request that never reached a provider, under the request ID the error carried in `X-Aigw-Request-Id`.

```console
$ aigw usage explain 01a2b5c0-21e0-79f8-8147-af0b8ef4166f
Model:    claude-fable-5-2
Refused:  No rule of the policy about access grants the person a model group with "claude-fable-5-2". (status 403, model_not_allowed)
```

A refusal that comes before the gateway has a route has no lines for a rule or a provider, as here.

`Refused` has one of twelve codes that start with `refused_`, which [Why the gateway refused it](../understanding/request-path.md#why-the-gateway-refused-it) lists.
A budget names itself with what was spent and its limit, and where no provider could take the request, each provider of the route is listed with its own reason, as in the table above.
The status and the error code in brackets are the ones the program got, so the [error codes](#error-codes) on this page lead on from there.

Three things explain a refusal without a record:

- The request had no valid token. Anybody can send such a request, so the gateway keeps nothing for it.
- The person sent many refused requests in a row. Each replica records the first six of a person in a minute.
- It is older than `store.keepRefusals`, which is 30 days by default.

## Status 503: the gateway cannot decide right now

| Message | Cause | Do this |
|---|---|---|
| `The gateway can't check your budget right now.` | Redis has been unreachable for more than five minutes, or came back empty and the workers are still restoring the spend | Bring Redis back. See [Handle an outage](operate.md#handle-an-outage) |
| `No provider is available for "<model>" right now.` | No upstream of the route can take this request, for example because the request names a second model that the upstream doesn't list | The log line `request refused` has `ruled_out`, with a reason for each upstream |
| `The gateway is busy.` | The replica holds more request bodies than `server.maxBufferedMiB` | Add replicas, or lower the number of streams per replica |
| `The gateway could not check its rules.` | A request policy failed to evaluate. `aigw_policy_errors_total` counts it | Upload the last good policies. `aigw policy check` finds the error in any of the directories `request`, `secrets` and `tool` |
| `The sign-in service that issued your token can't be reached.` | The gateway can't fetch the issuer's signing keys | Check the network path from `serve` to the issuer |

## Errors inside a stream

A stream has status 200 from its first byte, so an error after that can't change the status.

A provider that is overloaded often says so in the first event.
The gateway reads the beginning of every stream before it passes anything on, and treats such a start as a failed call: it tries the next upstream, and the client never sees it.

Once the first byte has reached the client, failover is over, because the client already holds part of an answer.
If the provider then sends an `error` event, the client gets that event unchanged and decides for itself; Claude Code and Codex retry.
The gateway records the request with status 502 and counts it in `aigw_upstream_errors_total` with a `kind` that starts with `stream_`.
The person pays for the tokens the provider counted until then; where it counted none, the gateway estimates them from the size of the request and of what was streamed.

## The command line

Start with `aigw status`: it checks the sign-in, the gateway and each connected program, and prints the command that fixes the first thing that is wrong.
Over SSH or in a container, where no browser can open, sign in with `aigw login --no-browser`.

| Message | Do this |
|---|---|
| `You are not signed in.` | `aigw login https://ai.example.com` |
| `Your session has ended.` | Your identity provider ended it. Run `aigw login` again |
| `aigw doesn't know where to sign in.` | Pass the gateway's address: `aigw login https://ai.example.com` |
| `aigw doesn't know which gateway to use.` or `... to ask.` | Sign in first, or pass `--gateway`, or set `AIGW_GATEWAY` |
| `The gateway at <address> didn't answer.` | Check the address, and that your VPN is connected |
| `The answer of <address> isn't what a gateway sends.` | The address belongs to something else, often a sign-in page of a proxy in front of the gateway |
| `<address> doesn't say how to sign in.` | The gateway has no app for the command line. Ask its operator to set `auth.cli`, or pass `--issuer` and `--client-id` |
| `The issuer refused the sign-in: ...` | The app at the issuer needs `http://localhost:8765/callback` as a redirect address |
| `The issuer's token is not a valid JWT.` | Try the other kind: `aigw login --token id` |
| `The browser's answer can't be received on ...` | Something else uses port 8765 on your machine |
| `The session could not be saved in the keychain.` | Unlock the keychain of your operating system |
| `Claude Code's settings file isn't valid JSON.` | Repair `~/.claude/settings.json`, then run `aigw setup` again. The command changes nothing before it can read the file |

Every error of `aigw` ends with the cause it wraps, after `because:`.

## Models that are missing from the list

- **In Claude Code, only Claude models appear.** Claude Code keeps the names that contain `claude` or `anthropic` from the gateway's list. `aigw setup` adds the others to the picker by name; run it again after the list changed.
- **In Codex, no model appears.** Codex reads the list only from an address that starts with `https`.
- **A model is missing for one person.** `GET /v1/models` lists what that person may use. Compare their groups, under **Users** in the web UI, with `aigw models get`.
- **A model is missing for everyone.** It has to be in `models`, listed at an upstream, and reachable by a route. `aigw config validate` reports each of these.

## When the gateway fails to start

The process prints one error and exits.

- `The configuration "<file>" has keys or values the gateway doesn't understand.` A key is misspelled; the cause names it.
- `The configuration has <n> problem(s).` Each line is one of them. `aigw config validate` prints the same list without starting anything.
- `The configuration uses variables that are not set: <names>.` Set them, or give them a default with `${NAME:-default}`.
- `The server can't listen on <address>.` Something else uses the port.

On Cloud Run a revision whose `/readyz` never answers doesn't get traffic, so a broken configuration ends at the `deploy` step of the [rollout](rollout.md).
