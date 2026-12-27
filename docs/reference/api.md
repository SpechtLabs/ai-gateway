---
title: API
order: 30
icon: mdi:api
---

Every request needs `Authorization: Bearer <token>` with a token from a configured issuer.
There are no API keys.
The [API explorer](api-explorer.md) shows the usage and administration paths as an OpenAPI document.

## Inference

The role `serve` answers these on port 8080.
The bodies are those of the original APIs, so their SDKs work unchanged.

| Address | Format |
|---|---|
| `POST /v1/messages` | Anthropic Messages |
| `POST /v1/messages/count_tokens` | Anthropic token counting |
| `POST /v1/responses` | OpenAI Responses |
| `POST /v1/responses/compact` | OpenAI compaction |
| `POST /v1/alpha/search` | The web searches that Codex runs itself. [What it can do](../understanding/web-search.md#searches-that-codex-runs-itself) |
| `POST /v1/chat/completions` | OpenAI Chat Completions |
| `POST /v1/systemone` | System One decisions |
| `GET /v1/models` | The models you may use, in the shape the caller reads: Anthropic's, OpenAI's, or with `client_version` in the query the catalog of Codex. The OpenAI shape also has `context_window`, `max_output_tokens` and `pricing` in US dollars per million tokens, where the gateway knows them, `capabilities` (`vision`, `pdf`, `tools`, `reasoning`, each only when known), and `formats`: the APIs that suit the model, the best first (`messages`, `responses`, `chat`). A client that speaks the first one is not translated, and `aigw setup` chooses by it |
| `GET /.well-known/ai-gateway` | Without a sign-in: the gateway's address and how to sign in. Nothing else |
| `GET /model/info`, `GET /model_group/info` | The same models in LiteLLM's two list formats |
| `GET /health/liveliness`, `GET /health/readiness` | The same answers as `/healthz` and `/readyz`, under LiteLLM's names. Nothing about models |

With MCP servers, the gateway speaks the Model Context Protocol over Streamable HTTP, in the revisions from `2025-03-26` to `2026-07-28`:

| Address | What it is |
|---|---|
| `POST /mcp/{server}` | [One MCP server](../guides/mcp-servers.md), for whoever may use it. `DELETE` ends a session of the older revisions, and `GET` with a session opens [the stream that says when the tools changed](../guides/mcp-servers.md#when-your-tools-change) |
| `POST /mcp` | [All servers of the caller as one](../guides/mcp-servers.md#all-servers-at-one-address), with tools named `<server>_<tool>`. Tools only. `?tools=search` shows [two tools in place of all](../guides/mcp-servers.md#two-tools-in-place-of-all) |

It also lists them as [an MCP registry](../guides/mcp-servers.md#clients-that-read-a-registry) does:

| Address | What it is |
|---|---|
| `GET /v0.1/servers` | The servers the caller may use, with `limit`, `cursor`, `search` and `version`. 401 without a token, unless `mcp.registry.anonymous` opens it for the public ones |
| `GET /v0.1/servers/{name}/versions` | The one version of a server. The name is `<host, reversed>/<key>`, with the slash encoded as `%2F` or as it is |
| `GET /v0.1/servers/{name}/versions/{version}` | The entry itself. `latest` and `1.0.0` name the same one |

With [`mcp.clients.signIn`](../guides/mcp-servers.md#programs-that-sign-in-by-themselves), the gateway is also an OAuth authorization server for its MCP addresses:

| Address | What it is |
|---|---|
| `GET /.well-known/oauth-protected-resource/mcp/{server}` | Names the gateway as the place to sign in for that address, as RFC 9728 describes. It answers the same for a name that is no server |
| `GET /.well-known/jwks.json` | Without a sign-in: the public keys of the tokens the gateway signs for [MCP servers with `auth: signed`](../guides/mcp-servers.md#a-token-the-gateway-signs), as a JSON Web Key Set. Only there with such a server |
| `GET /.well-known/oauth-authorization-server` | The gateway's own metadata, as RFC 8414 describes: the four addresses below, `S256` as the only challenge method, and no client secrets |
| `GET /auth/oauth/authorize` | Where a program sends the browser. Needs `client_id`, `redirect_uri`, `code_challenge` with `S256` and `resource`, the address of one MCP server |
| `POST /auth/oauth/token` | Trades a code or a refresh token for tokens. `503` with `temporarily_unavailable` means try again, never sign in again |
| `POST /auth/oauth/revoke` | Signs a program out, as RFC 7009 describes |
| `POST /auth/oauth/register` | Registers a program, as RFC 7591 describes. Only with `mcp.clients.registration.enabled` |

Every address also answers without `/v1`, as LiteLLM does.
[Move over from LiteLLM](../guides/migrate-from-litellm.md) lists what else a client of LiteLLM keeps.

Which models exist is only for people who signed in.
Every list above answers 401 without a token, and no document under `/.well-known` names a model, format or version.

Answers carry `X-Aigw-Request-Id`, which is also in the log, and one `X-Aigw-Budget` for each budget that applies:

```text
X-Aigw-Request-Id: 019b76da-a800-79dd-84e4-61268c8034f5
X-Aigw-Budget: weekly; remaining=12.40; limit=150.00; resets=2026-12-21T23:00:00Z
```

When a model declined and the gateway asked the next one of the request's `fallbacks`, the answer also carries `X-Aigw-Fallback-Request-Id` with the request ID of each further model, see [When a model declines to answer](../understanding/failover.md#when-a-model-declines-to-answer).

Errors come in the format of the API that was called, so a client shows the gateway's message as it would show the provider's.
A refusal for a used-up budget is a 429 with `X-Should-Retry: false`, because waiting a few seconds doesn't help; a 429 for a full quota or too many open requests has `Retry-After`.
[Troubleshooting](../guides/troubleshooting.md) lists every status with its messages.

A request can carry tags in `X-Aigw-Tags` or `X-Litellm-Tags`, separated by commas.
The gateway keeps the first eight that are at most 64 characters of letters, digits and `._:/=@-`, and ignores the rest.
They are stored with the usage event and are on the request's span as `aigw.tags`. A filter reads them as `"ci" in tags`.
A tag is never a label of a metric, because anyone can send any number of them.

A session is taken from `X-Claude-Code-Session-Id`, the session header of Codex, `X-Opencode-Session-Id`, `X-Session-Id` (OpenCode and Kilo) or `X-Litellm-Session-Id`, and otherwise from how the conversation starts.
A request of a subagent stays in the session of the main agent and carries the subagent in `agent`.
Where the program says more, the event also has `agentName`, what the program calls the subagent or its kind, and `agentParent`, the `agent` of the subagent that started it, which is empty directly below the main agent.
Both are cut at 128 characters, and a value with anything but printable ASCII is left out.
Claude Code names it in `X-Claude-Code-Agent-Id`.
Codex keeps `Session-Id` and sends the subagent's thread in `Thread-Id`, next to `X-Codex-Parent-Thread-Id` and `X-Openai-Subagent`, which is `review` for a review. Its name for an agent it started, such as `/root/tests`, becomes `agentName`.
OpenCode and Kilo give a subagent a session of its own and name the one that started it in `X-Parent-Session-Id`; the gateway files the request under that session.
What such a subagent costs is therefore part of the session that started it, in the list of sessions and in its timeline, and it is no session of its own.
Kilo names only the session one level up, so there a subagent of a subagent appears under the subagent above it.
The program is taken from the user agent, in lower case. Every name that starts with `codex` is the client `codex`, the desktop app included, and `Kilo-Code` is `kilo`.

## What the gateway changes

A request in the format of its provider reaches the provider as the client wrote it, and so does the answer on the way back.
The gateway reads both and edits bytes in place; it never decodes a body and writes it again.
Fields, content block types, tool types and events it has never heard of therefore pass through, and a new beta of a provider needs no new release.

| Part | Passed on | Changed |
|---|---|---|
| Request body | Every byte, including spacing and unknown fields | `model` gets the provider's name. Parameters that a [`drop` rule](policy-gateway-translation.md) names are removed, and [the reasoning effort for a model that doesn't reason](../understanding/failover.md#parameters-a-model-refuses). Requests to OpenAI formats get `store: false` |
| Request headers | `Anthropic-Version` and every `Anthropic-Beta` | Everything else stays at the gateway, your token above all. On Bedrock the betas move into the body, [below](#betas) |
| Answer headers | All of them | `Content-Length` |
| Stream | Every event, comment and line end, sent on as it arrives | Encrypted reasoning is sealed if `sealing` is on, so that it can move to another provider |

The gateway reads the token usage out of `message_start` and `message_delta` while the stream passes; it doesn't hold the stream back for it.
A stream reaches the client in the pieces the provider sent. Only a piece that ends in the middle of a line waits for the rest of that line.

A provider can fail after it started to answer, with status 200 and an `error` event inside the stream.
The client gets that event unchanged. The gateway records the request as failed with status 502, and counts it in `aigw_upstream_errors_total` with a `kind` that starts with `stream_`.

### Betas

A client of Anthropic's API asks for features in beta with the header `Anthropic-Beta`. Where that list has to go depends on the upstream.

| Upstream | What happens to the betas |
|---|---|
| `anthropic`, `foundry`, Bedrock's `mantle` endpoint | The header is passed on. A list an SDK wrote into the body as `betas` joins the header, and the field is removed |
| `bedrock` with the `runtime` endpoint | The provider reads the list from the body, so the gateway adds `anthropic_beta` at the end of the body and doesn't send the header. Names already in an `anthropic_beta` of the client stay first. Betas of features Bedrock doesn't have are left out and named in the event's `dropped`: the documented values for the Files API, code execution, the MCP connector, Agent Skills and the advisor tool, and the one for the fallback at the provider unless the request has `fallbacks`. A request with `fallbacks` goes on with its beta, and Bedrock answers |
| Any upstream reached through another format | The betas are left out, and `dropped` has `header.anthropic-beta`. Another vendor's model has none of these features |

The gateway doesn't judge a beta it doesn't know: it sends the name on, and the provider decides.
This is the one case where a request in its provider's format gets bytes the client didn't write. The same header gives the same bytes on every turn, and a request without betas isn't touched.
`betas: header` or `betas: body` on an upstream overrides the table.
The field, its place and the names of the betas are from the providers' documentation.

### Cache points

With [`promptCache.inject`](configuration.md#upstreams) a Messages request that sets no `cache_control` anywhere gets up to four: on the last tool, on the system prompt, and on the last two messages of the user.
That is where the gateway puts them in a request it translates.
A request with a marker of its own is never touched.
A plain string has no place for a marker, so the system prompt and every message of the user that is a plain string are written as the one text block they stand for.
Without the markers, each request is the beginning of the next one byte for byte; only the two markers on the user's messages move along with the conversation.

Turning it on changes the bytes of every request it applies to, so the first request of each running conversation misses the provider's cache once.
Roll it out like any change of bytes: first to one upstream or one model, watch the share of cached tokens in the usage summary, then to the rest.

### Tools

A tool whose JSON Schema isn't an object at its root is refused with a 400 before any provider is called, when the request has to be translated. Providers refuse such a schema with messages that don't name the tool, and the gateway doesn't rewrite a schema it can't know the meaning of.

Codex can ask a model to search for tools (`tool_search`) and runs the search itself.
Translated to another format, the search is an ordinary function, earlier searches are calls of it with the names of the found tools as their result, and the found tools join the tool list in the order they were found.
The model's call comes back to Codex as the `tool_search_call` it expects. A search that ran at OpenAI itself is left out with an entry in `dropped`, and what it found is still offered.
When a search finds new tools, the tool list grows, and the provider's cache starts again from there.

A request in another format than its provider's is translated, which keeps what both formats can say and reports the rest in the usage event.

Models under `retention: none` are the exception to passing unknown fields on: there the gateway refuses request fields and tool types it doesn't know to work with zero data retention.
After you have checked a new one with the provider, name it in `allow` of a [`require` rule](policy-gateway-model.md#decisions).

## Usage and administration

The role `admin` answers these on port 8082, and serves the web UI under `/ui/`.
A proxy can put both roles behind one address: send `/ui/`, `/api/` and `/auth/` to `admin` and everything else to `serve`.
Without a role you see your own usage, a viewer sees everyone's, and only an admin changes things.

| Address | Least role | Returns or does |
|---|---|---|
| `GET /api/v1/me` | user | Who you are, and `contentStorage` while the gateway keeps prompts and answers |
| `GET /api/v1/budgets/me` | user | What is left of your budgets |
| `GET /api/v1/models` | user | The models you may use, with price, limits and the providers in the order they are tried. `?all=true` adds the ones you may not use, with the groups that may. Viewers also see quota and the provider's own model ID |
| `GET /api/v1/connect` | user | What a program needs to use the gateway: addresses, sign-in, formats and version |
| `GET /api/v1/usage/events` | user | Single requests, for polling |
| `GET /api/v1/usage/events/{id}/decision` | user | [Why one request went where it went](../understanding/request-path.md#why-a-request-went-where-it-went). A request the gateway refused before it started answers here too, under the ID from `X-Aigw-Request-Id`, with `refused`. Your own requests, or all with the viewer or admin role |
| `GET /api/v1/refusals` | user | [Requests the gateway refused before they started](../understanding/request-path.md#why-the-gateway-refused-it), the newest first, with the reason of each and how many more were only counted. Takes `from`, `to`, `page`, and `user` for the viewer and admin roles |
| `GET /api/v1/usage/events/{id}/content` | admin and content reader | The request as the program sent it, as the provider got it, and the answer, where [`store.content` is on](../understanding/data.md#stored-content-is-a-setting). Needs a group of `auth.contentReaders` besides the admin role, and each read is written to the audit log as `content.read`. A 404 when nothing is stored for the request |
| `GET /api/v1/usage/summary` | user | Totals by `user`, `group`, `model`, `upstream`, `client`, `session`, `day` or `hour`, with the time spent, the failures a provider caused and the requests that needed a second provider. `top=N` keeps the N most expensive values of the first dimension and adds the rest up in rows whose key for it is empty |
| `GET /api/v1/sessions`, `/sessions/{id}` | user | Conversations and their cost |
| `GET /api/v1/filter/properties` | user | The names and types a filter expression can use, for the search field of the web UI and for `aigw usage get` |
| `GET /api/v1/mcp/servers` | user | [The MCP servers you may use](../guides/mcp-servers.md), with the address a client connects to and your `status` at each: `ready`, `connected`, `not_connected` or `expired` |
| `POST /api/v1/mcp/servers/{server}/connection` | user | Starts your own sign-in at a server with `auth: user`, and returns the `url` of its consent page. It works once, for ten minutes, and its answer counts only in a browser where you are signed in to the web UI |
| `GET /api/v1/mcp/servers/{server}/tools` | viewer | [The tools of a server](../guides/mcp-servers.md#approve-its-tools) with `tools: pinned`: what it offered at the last look next to what is approved, and the `state` of each |
| `POST /api/v1/mcp/servers/{server}/tools/check` | admin | Asks the server for its tools now and returns the same review. A server that doesn't answer is in `problem`, not an error |
| `POST /api/v1/mcp/servers/{server}/tools/approvals` | admin | Approves `tools`, each with its `name` and the `hash` of the offered definition. What changed in the meantime comes back in `changed`, untouched |
| `DELETE /api/v1/mcp/servers/{server}/tools/{tool}/approval` | admin | Takes the approval of one tool back |
| `GET /api/v1/mcp/calls` | user | [The calls of MCP tools](../guides/mcp-servers.md#see-what-was-called), the newest first, with the `decision` of each and `why`. `server`, `tool`, `decision`, `session`, `from` and `to` narrow the list. Users get their own; viewers and admins get everybody's, or one person's with `user` |
| `GET /api/v1/mcp/control` | viewer | [What is switched off](../guides/mcp-servers.md#stop-something-now) about MCP, and the servers with how many people are signed in at each |
| `PUT /api/v1/mcp/control/off` | admin | Switches MCP off for everyone, with a `reason` people are told. `DELETE` switches it on again |
| `PUT /api/v1/mcp/servers/{server}/disabled` | admin | Switches one server off, with a `reason`. `disconnect: true` also deletes everyone's sign-in there. `DELETE` switches it on again |
| `GET /api/v1/mcp/connections` | viewer | Who has a sign-in at MCP servers, or at one with `server`. No entry has a token |
| `POST /api/v1/mcp/disconnections` | admin | Cuts a `user` off from one `server`, or from all of them without one. The answer says for each server whether it confirmed |
| `GET /api/v1/mcp/sessions` | viewer | The sessions of MCP clients that called a tool in the last 24 hours |
| `POST /api/v1/mcp/sessions/endings` | admin | Ends one `session` |
| `GET /api/v1/mcp/authorizations/{id}` | user | What [a program that signs in by itself](../guides/mcp-servers.md#programs-that-sign-in-by-themselves) asks the caller to allow. The consent page reads it |
| `POST /api/v1/mcp/authorizations/{id}` | user | The caller's answer, `allow: true` or `false`. Answers with the address the browser goes to. A request is answered once |
| `GET /api/v1/mcp/clients` | user | The programs the caller allowed. Viewers and admins see somebody else's with `user` |
| `DELETE /api/v1/mcp/clients/{id}` | user | Takes a program's access away. People remove their own, admins anybody's |
| `DELETE /api/v1/mcp/servers/{server}/connection` | user | Deletes your sign-in at a server. `revoked` says whether the server took its tokens back as well |
| `GET /api/v1/users`, `/users/{id}`, `/users/{id}/budgets` | viewer | People and their budgets. With SCIM, the list also has [the people the identity provider sent](#people-and-groups) |
| `GET /api/v1/groups`, `/groups/{id}` | viewer | [The groups rules can name](#people-and-groups), and the people in one of them |
| `GET /api/v1/upstreams` | viewer | Health, quota and retention proof of each upstream. `mock` is true for the fake provider of a development setup; requests to every other upstream are billed by a real provider |
| `GET /api/v1/health` | viewer | How the providers did over a span of time, and [whose failure each failed request was](#whose-failure-it-was) |
| `GET /api/v1/config` | viewer | The active configuration, without secrets |
| `GET /api/v1/grants`, `/audit`, `/shadow/reports` | viewer | Extra budgets, the audit log and shadow reports |
| `POST` and `DELETE /api/v1/users/{id}/block` | admin | Blocks and unblocks a user, but not [one who never sent a request](#people-and-groups) |
| `POST /api/v1/grants`, `DELETE /api/v1/grants/{id}` | admin | Adds and revokes an extra budget |
| `POST /api/v1/shadow/runs`, `DELETE /api/v1/shadow/runs/{id}` | admin | Starts and stops a shadow run |

A valid token of an account that the identity provider disabled, deleted or never sent gets status 403 on every one of these addresses, and the answer has a `code` next to `message` and `advice`: `account_deactivated` or `account_not_provisioned`.
Signing in again doesn't help, which is why it isn't a 401.

## People and groups

A user in `/api/v1/users` has a `source`: `signIn` for someone who sent a request, `scim` for someone the identity provider sent who never did, and `both`.
Someone with the source `scim` has no `firstSeen` and no `lastSeen`, and the ID `scim:` followed by the ID the gateway gave them.
After their first request the ID is `issuer:user` as for everyone, and the old one still finds them.
It can take a minute after that request until the two are one entry.
Until then nobody knows the ID their token will have, so `POST /api/v1/users/{id}/block` answers 409 for them: disable them in the identity provider.

| Field | Meaning |
|---|---|
| `active` | False when the identity provider disabled or deleted the account. Someone it never sent is active |
| `provisionedGroups` | The groups the identity provider put them in, each with `id` and `name` |
| `externalId`, `userName` | What the identity provider sent by SCIM |
| `lastSync` | The last time the identity provider changed them |
| `groups` | The groups of their last request: the roles of the token, and the names and IDs of their provisioned groups |

`q` searches the name, the ID, and the user name, external ID and email that SCIM sent.

`/api/v1/groups` lists every group in one answer.
A group with the source `scim` was sent by the identity provider and has `members`, `lastSync` and, if the identity provider sent one, an `externalId` that rules can use in place of the name.
A group with the source `token` is a role from the tokens of people who sent a request; its ID is `token:` and the name, and its members are the people whose last request carried it.
A token role with the name of a provisioned group is that group, and isn't listed a second time.

`usedBy` names the places in the configuration that mean the group: `auth.adminGroups`, `auth.viewerGroups`, `auth.contentReaders`, `routes`, `dataPolicies`, `modelAccess.grants`, or `budgets.<name>`.
The three of `auth` are there for a provisioned group only if they name its ID, because [its display name gives no role](../understanding/users-and-groups.md#where-groups-come-from).
`/api/v1/groups/{id}` takes the ID, the external ID or the name, and adds `people`, the first 1,000 members by name.

With `scim` set up, `/api/v1/config` warns about every rule that names a group nobody has: no provisioned group has the name or the ID, and no person who sent a request has it as a role.
It also warns when one of the three lists of `auth` has the display name of a provisioned group.
With several issuers, it warns about every rule for a user that doesn't say whose user it is, as `aigw config validate` does.

## Whose failure it was

Every usage event of a failed request has a `side`, and every event lists the calls to providers it took in `tried`.
The gateway decides the side from the status the client got and the short code in `error`:

| `side` | Means | Codes |
|---|---|---|
| `provider` | A provider didn't answer, was too busy, answered with its own error or broke off mid-answer | `upstream_server_error`, `upstream_timeout`, `upstream_rate_limit`, `upstream_408`, `upstream_429`, `upstream_5xx`, `upstream_stream_…` |
| `gateway` | An error inside the gateway, or a provider refused the gateway's own login | `upstream_auth`, `refused_5xx` |
| `rule` | The gateway said no as an operator set it up to: a budget, a limit, a model the person may not use, a block | `refused_403`, `refused_429`, `budget` |
| `request` | The program sent something no provider accepts, it wasn't signed in, or it hung up | `upstream_400`, `upstream_413` and other `upstream_4xx`, `refused_400`, `refused_401` and other `refused_4xx`, status 499 |

A request that the gateway refuses is on the same side whether it had started or not, so the events and the counts of refused requests add up under one name.

Each entry of `tried` has the `upstream`, the `status` it answered with, the `millis` until its first byte or its failure, and a `kind` when the call failed: `rate_limit`, `server_error`, `timeout`, `auth`, or `stream` for an answer that began and broke off.
`upstream` on the event is the last provider that was called, and empty when the gateway ended the request before it called one.
The filter knows `side`, `error_code` and `tried`, so `side == "provider" && "bedrock" in tried` finds the requests behind a number.

A request the gateway refuses before it starts leaves no usage event: no sign-in, an unknown model, a used-up budget, too many requests at once.
Anybody can send such a request, and an event for each would let strangers fill the database.
They are counted instead, per minute and [error code](../guides/troubleshooting.md#error-codes), and never per person.
`aigw_requests_refused_total` has the same counts by status and reason.

`GET /api/v1/health?from=&to=&stepSeconds=` adds the events up, for every step and provider:

- `requests` that ended there and `failed` by side,
- `attempts`, `failedAttempts` by kind, and `rescued`: failed calls whose request was answered after all,
- `firstByteP50Millis` and `firstByteP95Millis` of the calls that were answered.

The bucket with an empty `upstream` holds the requests that never reached a provider.
Its `refused` counts the ones that were refused before they started, by side: `rule` for a budget, a limit or a missing permission, `request` for no sign-in, an unknown model or a body nobody can read, and `gateway` when the gateway couldn't decide.
`refusals` at the top of the report has the same requests for the whole span by error code.
Both are counts only. They aren't part of `requests`, and no search finds them, so a page that links its numbers to the request list leaves the link out for these.
Every other number of the report has usage events behind it.

It also returns `failovers`, which counts by model the requests that went from one provider to another with the time they lost, and `breaks`: every time the circuit breaker took a model out at a provider, with the failure that did it, what the provider said and a request ID to look up.
A break has `until`, the end of the pause, and gets `closedAt` when a request was answered there again. [Nothing probes an upstream that is out](../understanding/failover.md#when-a-request-moves), so a break without `closedAt` after `until` is one that no request has ended yet.
Without a time it covers the last 24 hours.
A span is at most 31 days, `stepSeconds` is in whole minutes up to a day, and a span has at most 1,500 steps.
The numbers start with the version that records them and leave with the events after `store.keepEvents`.

## Poll for usage

Pass the `nextCursor` of one answer as the `cursor` of the next.
Each event arrives once for a cursor, so save the cursor together with what you did with the events.
In Go, `Poll` in `pkg/client/usage` does this for you.
