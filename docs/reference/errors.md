---
title: Error codes
icon: mdi:alert-circle-outline
---

Every error the gateway answers with: its code, its status, its headers and its message.
[Troubleshooting](../guides/operate/troubleshooting.md) says what to do about each, and [Trace codes](trace-codes.md) lists the reasons the gateway records for a request it routed or refused.

## Where an error says what it is

| Place | Content |
|---|---|
| Header `X-Aigw-Error` | The code. On every error the gateway answers with, also when the body is a provider's own |
| Body, `error.aigw_code` | The same code, wherever the body is the gateway's own |
| Body, `error.type` and `error.code` | The values that clients of Anthropic and OpenAI already read. They keep the values those clients expect |
| Body, `request_id` | The request ID, where the format has such a field |
| Header `X-Aigw-Request-Id` | The request ID, on every answer |
| Header `X-Should-Retry: false` | On every 403 and on a used-up budget |
| Header `Retry-After` | On a 429 for too many requests at once, which has `2`, and for a full quota |
| Header `X-Aigw-Budget` | The state of each budget that applies, on every answer, also a successful one |

The body is in the format of the API that was called.
A code keeps its meaning.
A message is for people and can be reworded.

```text
X-Aigw-Budget: weekly; remaining=12.40; limit=150.00; resets=2026-12-21T23:00:00Z
```

## Codes

| Code | Status | Means | Troubleshooting |
|---|---|---|---|
| `sign_in_required` | 401 | No token, or one that is expired or not for this gateway | [401](../guides/operate/troubleshooting.md#status-401-not-signed-in) |
| `sign_in_unavailable` | 503 | The identity provider can't be reached to check the token | [503](../guides/operate/troubleshooting.md#status-503-the-gateway-cannot-decide-right-now) |
| `wrong_address` | 421 | The request went to a host name that takes none | [400](../guides/operate/troubleshooting.md#status-400-the-request-is-refused-as-written) |
| `unknown_endpoint` | 404 | The path isn't one the gateway serves | [400](../guides/operate/troubleshooting.md#status-400-the-request-is-refused-as-written) |
| `invalid_request` | 400 | The body can't be read: no JSON, no `model`, too deeply nested | [400](../guides/operate/troubleshooting.md#status-400-the-request-is-refused-as-written) |
| `unsupported_encoding` | 415 | The body is compressed | [400](../guides/operate/troubleshooting.md#status-400-the-request-is-refused-as-written) |
| `request_too_large` | 413 | The body is above `server.maxBodyMiB` | [400](../guides/operate/troubleshooting.md#status-400-the-request-is-refused-as-written) |
| `unsupported_request` | 400 | The request can't be put into the format of any provider of the model | [400](../guides/operate/troubleshooting.md#status-400-the-request-is-refused-as-written) |
| `unsupported_by_model` | 400 | No provider offers the model in the format the request came in | [400](../guides/operate/troubleshooting.md#status-400-the-request-is-refused-as-written) |
| `retention_feature` | 400 | Zero data retention is required, and the request uses a feature that isn't known to work with it | [400](../guides/operate/troubleshooting.md#status-400-the-request-is-refused-as-written) |
| `unknown_model` | 404 | The model isn't configured | [400](../guides/operate/troubleshooting.md#status-400-the-request-is-refused-as-written) |
| `model_not_allowed` | 403 | The person's groups don't include the model | [403](../guides/operate/troubleshooting.md#no-access-to-a-model) |
| `retention_unproven` | 403 | The model requires zero data retention and no provider confirms it right now | [403](../guides/operate/troubleshooting.md#no-provider-confirms-zero-data-retention) |
| `policy_denied` | 403 | The organization's policy refused the request | [403](../guides/operate/troubleshooting.md#a-message-of-your-own-organization) |
| `secret_in_prompt` | 403 | The prompt contains a secret | [403](../guides/operate/troubleshooting.md#the-prompt-contains-a-secret) |
| `account_blocked` | 403 | An admin blocked the account | [403](../guides/operate/troubleshooting.md#the-account-is-blocked) |
| `account_deactivated` | 403 | The identity provider disabled or deleted the account. A new token doesn't help | [403](../guides/operate/troubleshooting.md#the-account-is-deactivated) |
| `account_not_provisioned` | 403 | The token is valid, the identity provider never sent this account, and the gateway lets in only accounts it sent | [403](../guides/operate/troubleshooting.md#the-account-is-not-provisioned) |
| `budget_exhausted` | 429 | A budget is used up. Trying again before it starts over is pointless | [429](../guides/operate/troubleshooting.md#a-budget-is-used-up) |
| `budget_excludes_model` | 429 | The person's budget for this model is zero | [429](../guides/operate/troubleshooting.md#a-budget-does-not-allow-the-model) |
| `too_many_requests` | 429 | The person has too many requests running at once | [429](../guides/operate/troubleshooting.md#too-many-requests-at-once) |
| `quota_full` | 429 | Everyone together used up the model's quota for the moment | [429](../guides/operate/troubleshooting.md#the-quota-of-a-model-is-full) |
| `upstream_error` | the provider's | The body is the provider's own error, passed on. Only the header has this code | [429](../guides/operate/troubleshooting.md#a-429-in-the-words-of-the-provider) |
| `upstream_failed` | 502 | Every provider of the route failed | [502 and 504](../guides/operate/troubleshooting.md#status-502-and-504-the-provider-failed) |
| `upstream_timeout` | 504 | The last provider sent no first byte in time | [502 and 504](../guides/operate/troubleshooting.md#status-502-and-504-the-provider-failed) |
| `upstream_auth` | 502 | A provider refused the gateway's own login | [502 and 504](../guides/operate/troubleshooting.md#status-502-and-504-the-provider-failed) |
| `upstream_broke_off` | 502, or inside a stream | The provider's answer ended early | [Errors inside a stream](../guides/operate/troubleshooting.md#errors-inside-a-stream) |
| `answer_untranslated` | 502 | The gateway couldn't put the answer into the client's format, which is a bug | [502 and 504](../guides/operate/troubleshooting.md#status-502-and-504-the-provider-failed) |
| `no_provider` | 503 | Every provider of the model is ruled out right now | [503](../guides/operate/troubleshooting.md#status-503-the-gateway-cannot-decide-right-now) |
| `policy_unavailable` | 503 | The policy could not be evaluated, so nothing goes ahead | [503](../guides/operate/troubleshooting.md#status-503-the-gateway-cannot-decide-right-now) |
| `state_unavailable` | 503 | The gateway can't check budgets | [503](../guides/operate/troubleshooting.md#status-503-the-gateway-cannot-decide-right-now) |
| `gateway_busy` | 503 | The replica has no memory left for another request body | [503](../guides/operate/troubleshooting.md#status-503-the-gateway-cannot-decide-right-now) |
| `gateway_error` | 5xx | Any other failure inside the gateway | [503](../guides/operate/troubleshooting.md#status-503-the-gateway-cannot-decide-right-now) |

An error without a code of its own gets the broadest code that fits its status: `sign_in_required` for 401, `policy_denied` for 403, `unknown_endpoint` for 404, `request_too_large` for 413, `too_many_requests` for 429, `gateway_error` for 5xx and `invalid_request` for anything else.

A stream that the gateway translates between formats ends with the provider's error in the client's format, and that event has no code.

## Messages

The messages are the gateway's own, word for word, with `<...>` where a name goes.

### Status 401

| Message | Cause |
|---|---|
| `You are not signed in.` | The request has neither `Authorization: Bearer` nor `X-Api-Key` |
| `The credential is not a JWT. ... API keys don't work here.` | The program sent an API key, such as one that starts with `sk-` |
| `Your token expired at <time>.` | The program kept a token for too long |
| `Your token is older than <duration>.` | The token is still valid at the issuer, but older than `maxTokenAge` of the issuer in the configuration |
| `Tokens from "<issuer>" are not accepted here.` | The token comes from an issuer that isn't in `auth.issuers` |
| `Your token was issued for another application.` | The `aud` claim matches none of the issuer's `audiences` |
| `Your token has no claim "<name>".` | The issuer doesn't put the `userClaim` into this kind of token |
| `Your token has the wrong value in the claim "<name>".` | A claim under `match` differs |
| `Your token could not be verified.` | A bad signature, or keys the gateway doesn't know |

### Status 403

| Message | Code | Cause |
|---|---|---|
| `Your account doesn't have access to "<model>". You can use <models>.` | `model_not_allowed` | No rule of the access policy gives the person a model group with this model |
| `"<model>" requires zero data retention, and no provider confirms it right now. Your prompt was not sent.` | `retention_unproven` | A route or a `require` rule asks for `retention: none`, and no upstream of the model's route has a valid proof |
| `Your account is blocked.` | `account_blocked` | An admin blocked the person |
| The `message` of a rule, followed by `The rule's reason is "<reason>".` | `policy_denied` | A request policy denied the request |
| `Your prompt contains a secret.` and `The gateway found something that looks like "<detector>" in ...` | `secret_in_prompt` | Secret detection runs in `enforce` mode and the policy blocks this detector |

### Status 429

| Message | Code | Cause |
|---|---|---|
| `Your budget "<name>" is used up ($<spent> of $<limit>). It starts over in <time>, on <day>.` | `budget_exhausted` | The person spent their limit in this window. The day and time are in the budget's `window.timezone`, and in UTC for a budget without one. Amounts below one cent show four decimals |
| `Your budget "<name>" doesn't allow "<model>".` | `budget_excludes_model` | The person's limit in a budget for this model group is `0` |
| `You have too many requests running at once.` | `too_many_requests` | More than `server.maxConcurrentPerUser` requests of one person are in flight |
| `Everyone together has used up the quota of "<model>" for the moment.` | `quota_full` | Every upstream of the model is at its tokens-per-minute quota |

### Status 400, 404, 413 and 421

| Message starts with | Cause |
|---|---|
| ``The request has no `model`.`` | The body lacks the field |
| `` `previous_response_id` is not supported here`` | Stored responses live at one provider only |
| `Background responses are not supported here` | The provider would have to store them |
| `The service tier "<tier>" is not supported here.` | The gateway has no price for it |
| `Fast mode is not supported here.` | The same, for Anthropic's format |
| `The hosted tool "<type>" is not supported here` | The gateway has no price for it |
| `Web search isn't available for "<model>" here.` | The upstream has no web search and none is configured, or the model needs zero data retention and the search service stores queries |
| `"<model>" can't do this: no provider offers it in the format "<format>".` | No upstream of the model has this API and no translation exists, as for System One |
| `This model is reached through another API format, which has no equivalent for <feature>.` | The request is translated, and the feature would be lost |
| `Zero data retention is required here, and the request uses features that aren't known to work with it: <names>.` | A field or tool type the gateway doesn't know under `retention: none` |
| `The encrypted content was not issued by this gateway.` | The session began at another gateway and holds a compaction this one can't convert |
| `The encrypted content belongs to another user.` | A conversation was copied from someone else's account |
| `The model "<name>" doesn't exist here.` (404) | The name is not in `models`, and no rule of the models policy answers it with `serve` |
| `The request is larger than <n> MiB.` (413) | The body is above `server.maxBodyMiB` |
| `This address doesn't take requests.` (421) | The request reached the gateway under another host name than `server.publicURL` |

A 400 in the provider's own words passes through unchanged, with the code `upstream_error` in the header.

### Status 502 and 504

| Message | Status | Cause |
|---|---|---|
| `"<model>" didn't answer.` | 502 | Every upstream of the route failed with a server error, a rate limit or a broken connection |
| `"<model>" didn't answer.` | 504 | The last upstream sent no first byte within its `firstByteTimeout`, or within `failover.timeout` if it sets none |
| `The gateway could not use "<model>".` | 502 | A provider refused the gateway's own login. A 401, 402, 403 or 404 of a provider counts as this |
| `The provider's answer broke off.` | 502 | The connection to the provider ended before the answer did |

### Status 503

| Message | Cause |
|---|---|
| `The gateway can't check your budget right now.` | Redis has been unreachable for more than five minutes, or came back empty and the workers are still restoring the spend |
| `No provider is available for "<model>" right now.` | No upstream of the route can take this request |
| `The gateway is busy.` | The replica holds more request bodies than `server.maxBufferedMiB` |
| `The gateway could not check its rules.` | A policy failed to evaluate |
| `The sign-in service that issued your token can't be reached.` | The gateway can't fetch the issuer's signing keys |

## Messages of `aigw`

Every error of `aigw` ends with the cause it wraps, after `because:`.

| Message | Cause |
|---|---|
| `You are not signed in.` | The machine has no session |
| `Your session has ended.` | The identity provider ended it |
| `aigw doesn't know where to sign in.` | `aigw login` got no address and remembers none |
| `aigw doesn't know which gateway to use.` or `... to ask.` | No session, no `--gateway` and no `AIGW_GATEWAY` |
| `The gateway at <address> didn't answer.` | The address is wrong or can't be reached |
| `The answer of <address> isn't what a gateway sends.` | The address belongs to something else, often a sign-in page of a proxy in front of the gateway |
| `<address> doesn't say how to sign in.` | The gateway has no app for the command line in `auth.cli` |
| `The issuer refused the sign-in: ...` | The app at the issuer lacks `http://localhost:8765/callback` as a redirect address |
| `The issuer's token is not a valid JWT.` | The issuer's access tokens aren't JWTs |
| `The browser's answer can't be received on ...` | Something else uses port 8765 on the machine |
| `The session could not be saved in the keychain.` | The keychain of the operating system is locked |
| `Claude Code's settings file isn't valid JSON.` | `~/.claude/settings.json` can't be read. The command changes nothing before it can read the file |

## Messages at startup

The process prints one error and exits.

| Message | Cause |
|---|---|
| `The configuration "<file>" has keys or values the gateway doesn't understand.` | A key is misspelled. The cause names it |
| `The configuration has <n> problem(s).` | Each line is one of them. `aigw config validate` prints the same list |
| `The configuration uses variables that are not set: <names>.` | A `${NAME}` without a default has no value |
| `The server can't listen on <address>.` | Something else uses the port |
