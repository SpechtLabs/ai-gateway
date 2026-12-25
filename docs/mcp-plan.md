# MCP gateway plan

Status: a design, written on 2026-12-23. Five parts are built and described in [the guide](guides/mcp-servers.md). The first part of MM1: `/mcp/{server}` for both revisions, servers without a sign-in or with a shared credential, access groups and the address checks. MM2: `auth: user` with the sealed vault, the single refresher, the Tools pages, `aigw mcp` and the entries `aigw setup` writes. MM3: pinned tools with their review in the web UI and `aigw mcp review`, the policy kind `GatewayTool`, and the search for secrets in arguments. Of MM1, an end-to-end suite is still missing; upstream sessions are shared between replicas through Redis; of MM6, a server's questions are converted in every pairing of revisions and answered across replicas, and only the stream for list changes is missing; the older SSE transport to servers is built as `transport: sse`. Of MM3, catalogs per person are not built. MM4: a record of every call in a plain table with batched expiry in place of the partitioned one planned here, with its list in the web UI and `aigw mcp calls`, the metrics, and the levers under "Stop access" and `aigw mcp off`, `disable`, `end` and `disconnect --user`, which close open requests through a table of them on every replica. Of MM4, spans per call, closing idle streams on a drain, and a list of calls per session are still missing. MM5: the gateway as the authorization server of its own MCP addresses, off by default under `mcp.clients.signIn`, with opaque tokens kept as digests in place of the signed ones planned here, programs known by entry, by a metadata document or by registration, the consent page, and the list of allowed programs with `aigw mcp programs` and `forget`. No real client has been run against it. Of MM7, the registry at `/v0.1/servers` is built, with entries that carry no dates, and so are the `mcp` input of `GatewayRequest`, `aigw mcp managed-settings` and the combined `/mcp` address, which has tools only and takes no token of the gateway's own. MM8 is built: the limit of calls per person, server and minute, `auth: signed` and `auth: exchange`. For `signed` every replica makes its own key and publishes the public half through Redis, in place of one configured key, so there is nothing to store or rotate. Neither was run against a real authorization server. Of MM6 the notice that a list changed is built for the changes the gateway causes itself, on a GET stream and on `subscriptions/listen`. Of MM7 the tool search of MD24 is built as `/mcp?tools=search`. The end-to-end suite has specs for MCP since 2026-12-25: both generations of clients on every replica, the combined address, the search mode, the two ways to tell a server who calls, the call log, and a switch that reaches open streams. Two real clients have connected to the local stack, with a token in a header: Claude Code 2.1.358 in the stateless revision, and OpenCode 1.2.27 with `initialize` in `2025-11-25`. Neither was given a model, so no tool was called through them, and no client has signed in by itself (MM5). Of the metrics and spans of MM4, each message has a span and two gauges count open requests and waiting clients. Everything else is planned. Decisions are marked MD1 to MD24 and listed under [Decisions](#decisions). Facts that no test of ours has confirmed are marked MS1 to MS12 under [Open facts](#open-facts).

The inference gateway already sits between a coding agent and its models. This plan puts it between the agent and its MCP servers as well, so that one sign-in, one set of rules and one audit trail cover both.

```mermaid
flowchart LR
  C[Claude Code, Codex, OpenCode, editors] -->|inference| S[serve]
  C -->|MCP, the same sign-in| S
  S --> P[Bedrock, Foundry, Anthropic]
  S -->|the user's own token for that server| U[GitHub, Linear, Atlassian, internal servers]
  S <--> R[(Redis)]
  B[Browser] -->|connect, approve, revoke| A[admin]
  A --> PG[(Postgres)] & R
```

## What the research found

Ten research reports stand behind this plan: the MCP specification and its registry, eleven dedicated gateways, the MCP features of LiteLLM and six other LLM gateways and platforms, the identity vendors, Microsoft and GitHub, published attacks and operational failures, and eleven clients read from their documentation and source. Each claim in them is marked as read or as a search result only. The points that decide the design:

**There is no MCP v2. The current revision is `2026-07-28`, and it is stateless.** It removes `initialize`, `Mcp-Session-Id`, the GET stream, resumability and requests from the server to the client. A client asks `server/discover`, sends its version and capabilities with every request, and gets server input requests back as a result (`InputRequiredResult`) that it answers with a new request. That is what makes the protocol proxyable, and it is what "v2 between client and gateway" means in practice. See the [changelog of 2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/changelog.md).

**Clients are split between the two eras, so the gateway has to speak both.**

| Client | Revision it sends | One sign-in without OAuth | URL elicitation | Longest tool name |
|---|---|---|---|---|
| Claude Code 2.1.323+ | Probes `2026-07-28`, falls back to `2025-11-25` | `headersHelper`, at user scope or in `managed-mcp.json` | Yes | 128 with its `mcp__server__` prefix |
| Codex 0.180 | `2025-06-18`; the new revision is behind a flag | `http_headers_helper` | Yes, as a request, not as error `-32042` | 128 |
| OpenCode 2.6 | Probes `2026-07-28` | `identities`, shared with the model provider | Yes | No limit found |
| VS Code | `2025-11-25` | None for a custom issuer | Yes in the editor client | 64 with an 18-character prefix |
| Cursor | `2025-11-25` | None | No evidence | 60 for server plus tool |
| Gemini CLI, Zed, Cline | `2025-11-25` | Static header only | No | 63 or 64 |
| Goose, Devin CLI | `2026-07-28` | Static header only | Form mode only in Goose | Not confirmed |

**Sign-in is where products and clients break.** A study of 119 remote servers with OAuth found a flaw in every one, and 96% accepted a redirect address chosen by an attacker at registration ([arXiv 2605.22333](https://arxiv.org/html/2605.22333v1)). Gateways that hold one client registration upstream and let clients register freely are open to the confused deputy attack; FastMCP, Cloudflare's library and Square's server each shipped it ([Obsidian Security](https://www.obsidiansecurity.com/blog/when-mcp-meets-oauth-common-pitfalls-leading-to-one-click-account-takeover)). On the client side, Claude Code, Cursor, VS Code and Codex all have open reports of lost sign-ins when two processes refresh one rotating token.

**Entra can't be the authorization server for MCP clients today.** It has no dynamic registration, its support for client metadata documents is a preview that Microsoft's own clients don't use, and several clients send it a `resource` or scope it refuses ([Microsoft Learn](https://learn.microsoft.com/en-us/entra/agent-id/client-id-metadata-documents)). Enterprise-managed authorization (ID-JAG) would remove the per-server consent, but Okta is the only identity provider that issues the assertion for Claude, and Claude Code removed its support in 2.1.352.

**A registry does not enforce anything.** GitHub calls its registry restriction "not prioritized" and says users can bypass it by editing a file. Only clients from the Copilot family and Devin read a custom registry address, and Copilot reads it without signing in. Claude Code, Codex and Cursor have no registry setting at all: they take servers and allowlists from managed settings.

### What others do well

- **LiteLLM** pins tool definitions: it serves the approved names, descriptions and input schemas, refuses tools added later, and alerts with what changed. It also has the widest access model, down to which parameters of a tool a key may send, and a workflow for proposing and approving servers.
- **Cloudflare's portals** are the best-engineered product read. They accept clients of both generations and choose the upstream's revision independently, sync tool lists with an admin credential so that listing never depends on a person's token, and give people tools inside the client to list and switch servers, with a link to a page for the rest.
- **AWS AgentCore** binds a consent to the person who started it and gives the link 10 minutes. It also turns the URL error of `2025-11-25` into an input request for newer clients.
- **agentgateway** answers a denied tool call with HTTP 200 and `isError`, so that a client shows the reason and doesn't take the session for broken.
- **Langfuse**, whose MCP gateway launched two days before this plan, lists the tools of the servers a person has connected and answers a call to an unconnected one with a link.
- **Obot** serves the official registry API filtered per user, documents managed settings for Claude Code, and separates an Auditor role that may read payloads from admins who may not.
- **Arcade** asks for upstream consent through URL elicitation, which it co-wrote, and filters the tool list per user.
- **Mintive** has the best revocation screen: filter by server or owner, preview the matches, type to confirm.
- **Agent Router** (formerly Envoy AI Gateway) writes authorization rules in CEL over the tool and its arguments.
- **Kong** keeps session state inside an encrypted session ID, so any node can read it.
- **TrueFoundry** supports the widest set of upstream sign-in methods and already accepts `2026-07-28`.
- **Composio**, after its breach, encrypts each organization's tokens under its own wrapped key and never returns a token through its API.

### Where they fall short

| Weakness | Where it was read |
|---|---|
| A refresh token is rotated twice by two workers, and the user has to sign in again | Obot #8179, ToolHive #5047 and #6831, ContextForge's vault note, MetaMCP #338 |
| Sessions tied to one replica | ContextForge forwards to the owning worker over Redis pub/sub and hangs for 30 s when it dies (#5485). Kong lists session sharing between instances as not supported |
| Revoking doesn't end anything | TrueFoundry doesn't revoke at the provider. ContextForge answers `DELETE` with 200 and keeps the session (#7344). No identity vendor documents ending tokens it already issued |
| Requests to addresses the upstream chose | LiteLLM (GHSA-p8hg-wgxh-3m7x, 2026-12-18), ContextForge three times, Spring AI |
| A fallback that lets anyone in | LiteLLM CVE-2026-59822: a made-up bearer token reached MCP tools, and it is reported as exploited |
| Tool definitions trusted as sent | Only LiteLLM pins them, and it still serves annotations and output schemas live, which is where a tool says whether it is destructive. Docker's gateway let the last server win a name (CVE-2026-76097) |
| Audit without content, or with all of it | Cloudflare logs no arguments and no results. Langfuse and Portkey record both for everyone who can read traces. Runlayer's export is unredacted |
| Tokens handed out | LiteLLM's documented sign-in returns the upstream's access and refresh token to the client. Arcade's header mode gives clients a key that can act as any user |
| Policy only at call time | Pomerium filters `tools/call` but not `tools/list`, so people see tools they can't call |
| One key guards everything | Composio's breach in May 2026 exposed about 5,000 connections through a credential cache |
| Hosted consent brokers | Runlayer's installs need to reach its broker. Vercel and Square refuse redirect addresses of gateways they haven't approved |

LiteLLM is the product this gateway replaces, so its record matters most.
It has more MCP features than anything else read: an aggregated endpoint and one per server, tool search, per-user OAuth with tokens encrypted in its database, token exchange, pinning, approval.
What its users report is that these don't hold up on several workers.
Open issues, read as titles, say that a disconnect leaves the credential usable on other replicas (#37498), that a token exchange fails with `invalid_grant` on several workers (#49640), that a lost answer to a refresh is not survived (#49643), that it never opens a new session after an upstream's 404 (#56014), and that OAuth sessions on `/mcp` ignore budgets, blocked keys and tool permissions (#48168).
A closed one had `tools/call` fail when another replica had served `tools/list` (#42655).
A user reported on 2026-12-15 that its registration endpoint accepts any redirect address without a sign-in ([#58775](https://github.com/BerriAI/litellm/issues/58775)).
Its registry is at a path of its own, which Copilot doesn't read.

### What this gateway can do that a separate MCP gateway can't

It sees the inference requests. Every agent sends the names of its tools to the model, and Claude Code, Codex and Devin name MCP tools `mcp__<server>__<tool>`. So the gateway can tell which MCP servers a client has loaded, including ones that never pass through it, and a rule can flag or refuse the model call. No product in the research has this, because none of them carries both kinds of traffic.

## Architecture

MCP traffic is served by `serve`, on the address clients already use. Everything that needs a browser or Postgres is served by `admin`.

| Path | Role | Does |
|---|---|---|
| `POST /mcp/{server}` | `serve` | One upstream server, with its tool names unchanged |
| `POST /mcp` | `serve` | Every server the caller may use, with prefixed tool names (MD3) |
| `GET /.well-known/oauth-protected-resource/mcp/...` | `serve` | Where a client finds the sign-in. Names no server |
| `GET /v0.1/servers...` | `serve` | The registry, filtered for the caller |
| `/oauth/...`, `/.well-known/oauth-authorization-server` | `admin` | Sign-in for clients that can't send a header (MD6) |
| `/ui/tools`, `/auth/mcp/callback`, `/oauth/client.json` | `admin` | Connecting a person to an upstream server |
| `/api/v1/mcp/...` | `admin` | Servers, grants, sessions, calls, approvals |

The code is a new domain, `pkg/mcp`, laid out like the others: `interface.go`, an implementation, an `otel` wrapper and `mocks/`. It can't live under `pkg/gateway`, whose import rules it would inherit, and it can't use the provider transport, which only `pkg/provider` and `pkg/gateway/execute` may import. It gets its own HTTP client with the address checks below.

### A tool call

```text
 1  verify the token                        in memory, the same verifier as inference
 2  blocked? server allowed for this group? in memory, from the snapshot
 3  parse the JSON-RPC request, check it against the Mcp-* headers
 4  tool pinned and approved?               in memory, from the published catalog
 5  tool policy (Sigil)                     in memory
 6  secret scan of the arguments            in memory
 7  get the user's upstream token           Redis, one read; a refresh takes a lock
 8  call the upstream                       its own session, if it has one, comes from Redis
 9  stream the answer back, with a comment every 20 s
10  record the call                         Redis stream, written to Postgres by the worker
```

Steps 1 to 6 touch nothing outside the process. Postgres stays off this path, as it does for inference.

### Sessions

The stateless revision needs none, so a request from Claude Code, OpenCode, Goose or Devin can land on any replica.

For clients that still open with `initialize`, the session ID carries the revision agreed on and the time it was issued, and a digest that ties it to the person and the server. Every replica can check it, so there is no session table to look up and no replica that owns a session. Kong keeps its session state inside the ID too, encrypted. This one holds nothing secret and grants nothing, because every request still carries a token, so it needs no key. A session that was ended is on a short list in the snapshot, which replicas reload every 2 s, and gets a 404, which Claude Code, Cursor, VS Code and Codex answer by starting a new one.

Upstream servers that still use sessions are the one place where state remains. The gateway keeps the upstream's session ID in Redis under the user, the server and the client's session, initializes it under a lock, and on a 404 from the upstream initializes again and repeats the request once. The client never learns of it.

Each session also leaves a record for people: who, which client, which server, since when, last call. That record is what the session list in the UI shows and what "end this session" acts on.

### What passes through

| Feature | First release | Later |
|---|---|---|
| Tools, including structured output and annotations | Yes | |
| Progress and cancellation | Yes | |
| Resources and prompts | Yes, read through | |
| Server instructions | Yes, cut at 4,096 characters, which is Claude Code's limit | |
| Input requests of the upstream (elicitation) | Between a stateless client and a stateless upstream, unchanged | Converted for clients and upstreams of the older revisions (MM6) |
| Notifications that a list changed | Replaced by `ttlMs` on lists. A GET stream is answered with 405 | Built: a GET stream and `subscriptions/listen`, fed over a Redis stream, for the changes the gateway causes itself |
| Sampling, roots, logging | No. All three are deprecated in `2026-07-28` | |
| stdio | Never. HTTP and SSE upstreams only | |

## Signing in to the gateway

The gateway accepts the same token for MCP as for inference: a JWT of the configured issuers, checked by the same verifier and against the same directory. A person who is blocked or deprovisioned loses MCP in the same two seconds.

**A header from `aigw` is the first way in (MD5).** Claude Code runs a `headersHelper` on every connection and again after a 401, Codex has `http_headers_helper`, and OpenCode shares one `identities` entry between its model provider and its MCP servers. `aigw mcp headers` prints the header from the session that `aigw login` keeps in the keychain, and `aigw setup` writes the server entries. Nobody signs in a second time, the gateway issues nothing, and no registration exists that an attacker could abuse. This covers the three clients the gateway supports for inference.

Two details from Claude Code's documentation shape the setup: its own credential variables read as empty inside an MCP entry, so `Bearer ${ANTHROPIC_AUTH_TOKEN}` can't work, and `managedMcpServers` entries may not carry a helper. The entries therefore go to user scope through `aigw setup`, or to `managed-mcp.json` through device management.

**OAuth is the second way, for clients without a helper (MD6).** Cursor, VS Code, Gemini CLI, Zed, Cline and Goose can only run OAuth. For them `admin` acts as an authorization server that sends the person to the identity provider and issues its own short-lived tokens. It is built to the attacks that were read:

- Its issuer is the origin itself. Claude Code and Cursor both have open reports of looking in the wrong place when the issuer has a path.
- Each `/mcp/{server}` has its own metadata document whose `resource` equals that URL exactly, because VS Code and Gemini CLI refuse anything else. The document is the same for a name that exists and one that doesn't.
- Clients are known by a metadata document (Claude Code, VS Code, Cursor, Zed, Goose and OpenCode publish one) or by a registration an admin entered. Dynamic registration is off by default. Turned on, it takes loopback addresses and a configured list only.
- Redirect addresses match as exact strings, apart from the port of a loopback address.
- Every authorization shows a consent page that names the client and its redirect address, even for a client that was seen before.
- An access token is bound to one resource and lasts an hour. A refresh token is rotated, and the one before it stays valid for 60 seconds, since several clients refresh from two processes at once. Every refresh asks the directory again.
- The gateway never accepts one of these tokens upstream and never passes a client's token on.

Tokens issued this way are still the result of an OIDC sign-in and die with the account, so they don't bring back API keys.

## Signing in to upstream servers

Each server in the config names one of these:

| `auth` | The upstream sees | Use for |
|---|---|---|
| `user` | The person's own OAuth token, which the gateway keeps | GitHub, Linear, Atlassian and anything else with per-person permissions |
| `exchange` | A token the gateway gets for the person without asking them: Entra on-behalf-of, RFC 8693, later ID-JAG | Internal servers behind the same identity provider |
| `service` | One credential for everyone, from a secret reference or client credentials | Read-only servers such as documentation |
| `signed` | A short JWT signed by the gateway that names the person | Internal servers that trust the gateway |
| `none` | Nothing | Public servers |

### Connecting a person

For `auth: user` the gateway is an OAuth client of the upstream. It registers with a client an admin entered, with its own metadata document at `/oauth/client.json`, or dynamically, in that order. It always uses PKCE, sends `resource`, checks the `iss` of the answer, and stores what it gets under the issuer.

The person connects in one of four ways, whichever comes first:

1. In the UI, under Connections, before they need it.
2. With `aigw mcp connect <server>`, which opens the same page.
3. Through URL elicitation at the first tool call, in Claude Code, Codex, OpenCode and VS Code. The client asks whether to open the link, and repeats the call afterwards.
4. Through a tool result with the link in plain text, for clients that have no elicitation.

Every link leads to the gateway's own page, never straight to the upstream, and is good for 10 minutes. The page requires the web sign-in, shows which server will get which permissions, and only then redirects. The callback is accepted only from the browser session of the person the link was made for. That is the control whose absence made the account takeovers above possible: an attacker who sends their link to someone else gets a page that says the link belongs to another person.

### Keeping the tokens

- A token is sealed with XChaCha20-Poly1305 before it leaves the process, like stored content is today. The sealed value is bound to the user, the server and the issuer, so it can't be copied onto another person's record.
- The keys are a keyset of their own, `mcp.vault`, wrapped by a cloud KMS and separate from the keys for content. `serve` and `admin` hold them. The worker, which copies the records to Postgres, never does. A job re-seals old records after a rotation.
- Postgres holds the record, and Redis a sealed copy for `serve`. If Redis is emptied, the worker fills it again.
- No API, page or log line returns a token. There is nothing to read back.
- **One refresher per person and server.** A refresh takes a Redis lock, reads the stored token again first, saves the new refresh token before it uses the new access token, and after an `invalid_grant` reads once more before it declares the connection lost. This is the answer to the most common failure in the research.
- A refresh token the gateway couldn't save before Redis was lost costs that person one new consent. The window is the two seconds until the worker has written it.

### Addresses the upstream chooses

An upstream's metadata tells the gateway where to send secrets, so it is treated as hostile. Issuer and endpoints are pinned when an admin approves the server and must not change afterwards. Every outgoing request, including the fetch of a client metadata document, resolves the name once, refuses private, loopback, link-local and metadata addresses unless the server is marked `private: true`, connects to the address it checked, follows no redirect, and reads at most 1 MiB in 10 seconds.

## Servers, tools and rules

**Servers are config (MD10).** A server has a key of at most 16 characters from `a-z`, `0-9` and `-`, which keeps the combined name within Cursor's 60 characters and avoids the underscore that Gemini CLI splits on. Access works like model access: groups of servers, grants to directory groups, and a `restricted` flag for servers that need a grant.

Both blocks exist today.
The second needs `mcp.vault` as well.

```yaml
mcp:
  servers:
    docs:
      url: https://mcp.docs.example.com/mcp
      auth: service
      credential: gcp-sm://mcp-docs-token
  groups:
    common: [docs]
  access:
    default: [common]
```

```yaml
mcp:
  servers:
    github:
      url: https://api.githubcopilot.com/mcp/
      auth: user
      oauth: {clientId: Iv1.example, clientSecret: gcp-sm://mcp-github, scopes: [repo, read:org]}
  vault:
    active: "2026-12"
    keys:
      - {id: "2026-12", secret: gcp-sm://mcp-vault-2026-12}
```

**Tool definitions are pinned (MD11).** When an admin approves a server, the gateway stores every tool's name, description, schema and annotations and a hash over them. `tools/list` is answered from that catalog, in a fixed order, with `ttlMs`. Three things follow:

- A definition that changes upstream doesn't reach anyone. The changed tool is held back and shown to an admin as a diff to approve. This closes the "rug pull", where a server shows a harmless description first and a different one later.
- A person sees the tools of a server before they have connected to it, and the first call starts the connection.
- Listing tools costs no upstream request, keeps working while the upstream is down, and gives the model the same bytes every turn, which keeps the prompt cache.

Control characters and invisible Unicode are removed from names and descriptions before they are pinned. A server whose tool list differs per person sets `catalog: perUser` and is fetched with their token instead, with new definitions still checked against the approved names.

**Rules are a new Sigil kind (MD12).** `GatewayTool` is evaluated for every tool when it is listed and again when it is called, so a tool a person can't call is also one they don't see.

```sigil
policy gateway.tool: GatewayTool@1

let contractor = "contractors" in user.groups

when contractor and tool.destructive {
  deny(reason: tool_not_allowed, message: "Contractors can't run tools that delete or overwrite.")
}

when server.name == "github" and tool.name == "merge_pull_request" and call.arguments["base"] == "main" {
  deny(reason: tool_not_allowed, message: "Merging to main goes through the merge queue.")
}

when server.name == "jira" and not tool.read_only {
  flag(reason: write_access, message: "A write to Jira.")
}
```

Its inputs are `user`, `client`, `server` (name, groups, auth), `tool` (name, `read_only`, `destructive`, `open_world`, from the pinned annotations) and `call` (the top-level string, number and boolean arguments, and `listing`, which is true while a list is filtered). Decisions are `deny`, `flag` and `allow`, with `allow` as the default, shadowed through candidate policies like the request rules.
A denied call is answered as a tool result with `isError` and the rule's message, with HTTP 200, so the model and the person read the reason and the client keeps its session.

**Unapproved servers are a rule on inference requests (MD13).** `GatewayRequest` gets a new input, `mcp`, with the server names found in the tool names of the request and the subset that isn't in `mcp.servers`:

```sigil
when any server in mcp.unapproved: true {
  deny(reason: mcp_not_approved, message: "This session has MCP servers that aren't approved. Remove them or add them through the gateway.")
}
```

The names are the client's, so someone determined can rename a server to match an approved one. The rule finds what people set up without thinking about it, which is most of it, and `flag` shows how much there is before anyone is refused. The hard control stays with the client: `aigw mcp managed-settings` prints the allowlist for Claude Code and Copilot (`allowedMcpServers` with `serverUrl: https://<gateway>/mcp/*`), for Codex (`requirements.toml` with a prefix match) and for OpenCode (`policies`).

**Arguments are scanned for secrets** with the scanner and the `SecretFinding` rules that already guard prompts. A private key in a tool argument is on its way to a third party.

## Ending access

Five levers, from narrow to wide. Each one writes its effect to Redis first, where every replica sees it within 2 seconds, then the record and its audit entry to Postgres, and says exactly which half failed if one did.

| Lever | Ends |
|---|---|
| End a session | One client's session with one server. Its open streams are closed, its next request gets a 404 |
| Disconnect a person from a server | Their token is deleted and revoked at the upstream (RFC 7009) where it offers that; open calls are cut |
| Disconnect a person from everything | The same for all their servers. Blocking a user, which exists today, now includes it |
| Disable a server | Nobody reaches it. Tokens are kept unless "and revoke" is chosen |
| Turn MCP off | Every MCP request is refused. Inference is not affected |

Replicas keep a table of their open MCP streams by user, server and session and cancel the matching ones when the snapshot changes. The same table lets a draining replica close idle streams instead of waiting out the drain timeout, which today nothing does.

## Audit and telemetry

Every call becomes one event: who, which client and client session, which server and tool, the decision and the rule behind it, the upstream's status, duration, sizes of arguments and result, and a hash of the arguments. Events take the route that denials take today, through a bounded Redis stream and the worker into a partitioned Postgres table.

Arguments and results are content. They never reach a log, a span or the events. Whoever turns `store.content` on gets them sealed, for the configured time, and readable by the content role only, which is the separation Obot has and Runlayer's export lacks.

Each call has a span that names the server, the tool and the outcome, and metrics without user labels: calls by server, tool and outcome, upstream latency, refreshes and their failures, connections waiting for consent, held-back tool definitions.

The UI gets four pages, built from the tables and dialogs that exist:

- **Connections**, for everyone: the servers a person may use, which are connected, connect and disconnect.
- **MCP servers**, for admins: health, who is connected, held-back definitions with their diff, disable.
- **MCP sessions**: live and past sessions with their calls, and the end-session action.
- **Tool calls**: the log, filtered by person, server, tool and decision, next to the refusals page.

## Registry

`GET /v0.1/servers`, `/v0.1/servers/{name}/versions` and `/v0.1/servers/{name}/versions/{version}` follow the official OpenAPI document with the `server.json` schema of 2025-12-11. A server appears as `<reversed gateway host>/<key>` with one remote, `https://<gateway>/mcp/<key>`.

The registry requires the same sign-in as everything else and lists what the caller may use (MD15). That keeps the rule that nothing unauthenticated names a model, extended to servers. Copilot can't sign in to a registry, so `mcp.registry.anonymous: true` opens it with CORS headers for the servers marked `listed: public`, for whoever accepts that trade.

For the clients with no registry setting, `aigw setup` writes the entries and `aigw mcp managed-settings` prints the managed ones.

## Decisions

| | Question | Recommendation |
|---|---|---|
| MD1 | Which revisions towards clients? | Both: `2026-07-28` natively, `2025-11-25` and older through session IDs that every replica can check |
| MD2 | Which transports upstream? | Streamable HTTP of both eras and legacy SSE. No stdio |
| MD3 | One endpoint or one per server? | One per server first, because clients add their own prefix and allowlists match a URL pattern. The combined `/mcp` follows in MM7 with names `<key>_<tool>` |
| MD4 | Which role serves MCP? | `serve` for the protocol, `admin` for everything with a browser or Postgres |
| MD5 | How do Claude Code, Codex and OpenCode sign in? | With a header from `aigw`. No second sign-in |
| MD6 | Become an authorization server for the other clients? | Yes, in MM5, brokered to the identity provider, with dynamic registration off |
| MD7 | Pass a client's token to an upstream? | Never |
| MD8 | Where do upstream tokens live? | Sealed in Postgres, with a sealed copy in Redis for `serve` |
| MD9 | Which keys seal them? | Their own keyset, wrapped by KMS, never given to the worker |
| MD10 | Servers in config or in the UI? | Config, like routes and budgets. The UI operates them |
| MD11 | Trust tool definitions as sent? | No. Pin at approval, hold back changes |
| MD12 | How are tool rules written? | A Sigil kind, `GatewayTool`, applied to lists and calls |
| MD13 | Detect MCP servers that bypass the gateway? | Yes, from tool names in inference requests, as an input to `GatewayRequest` |
| MD14 | Who refreshes a token? | `serve`, one at a time per person and server under a Redis lock |
| MD15 | Registry without sign-in? | No by default. An opt-in for Copilot, for servers marked public |
| MD16 | How does a person connect? | UI or CLI ahead of time, URL elicitation at the first call, a link in the tool result as the last resort |
| MD17 | Enterprise-managed authorization? | Built as `auth: exchange`: RFC 8693 token exchange, or the on-behalf-of flow of Entra, with the token the person signed in with. It needs that token, so it works for clients that send the identity provider's token and not for programs that signed in at the gateway (MM5) or for the browser |
| MD18 | Store arguments and results? | Only under `store.content`, sealed |
| MD19 | What does blocking a user do to MCP? | Ends their sessions and disconnects them everywhere |
| MD20 | Redis outage? | As for inference: 5 minutes on what the replica knows, then refuse. No refresh during that time |
| MD21 | Rate limits? | Calls per person and server per minute, in config |
| MD22 | Charge for tool calls? | No. They are counted, not priced |
| MD23 | A broken tool policy? | Denies, as the request policy does |
| MD24 | Tool search for clients without it? | Not now. Claude Code, Codex, Cursor and VS Code defer tools themselves, and a search tool in front of them would hide the tools from their own search. It comes with the combined `/mcp` endpoint (MM7) as a mode a client opts into, as a keyword search over the pinned catalog, so it needs no embedding model and gives the same answer on every replica. Built that way, except that it searches the list a person gets and not the pinned catalog alone. What moves forward instead is a check at approval that the key and the longest tool name fit the 60 characters some clients allow |

## Open facts

| | Fact | Test that settles it |
|---|---|---|
| MS1 | Claude Code runs a user-scope `headersHelper` for an `http` server and repeats it after a 401 | The e2e suite with Claude Code against the local stack |
| MS2 | Claude Code shows a URL elicitation from a user-configured server on both revisions | The same, with a server that needs consent. Two issues said it didn't work in 2.1.237 to 2.1.252 |
| MS3 | Codex shows a URL elicitation sent as a request on `2025-06-18` | The same with Codex |
| MS4 | Claude Code accepts a gateway that answers `server/discover` and never issues a session ID | Half confirmed on 2026-12-25: `claude mcp list` of Claude Code 2.1.358 reports every address of the local stack as connected, the combined one and the search mode included. It sends `server/discover` and `tools/list` in revision `2026-07-28`, and opens no session. Whether a session then shows the tools needs a model, and was not tried |
| MS5 | The 128-character limit holds for `mcp__<key>__<tool>` with the longest tool names of GitHub and Atlassian | A catalog test over their pinned definitions |
| MS6 | GitHub's, Linear's and Atlassian's servers accept the gateway's redirect address | A connection to each with a test account. Vercel and Square are known to refuse |
| MS7 | Entra's on-behalf-of flow gives a token an internal MCP server accepts | A test tenant |
| MS8 | Upstreams of the stateless revision answer `server/discover` as specified | The mock, and each real server at approval |
| MS9 | Cursor falls back to SSE on a 400, so the gateway must answer 401, not 400, to a request without a token | Cursor against the local stack |
| MS10 | VS Code doesn't send `MCP-Protocol-Version` after `initialize` | VS Code against the local stack |
| MS11 | Every client sends a session ID of 60 characters back unchanged | Checked per client in e2e |
| MS12 | LiteLLM's open issues say what their titles say, and are still open | Read each one before the comparison with LiteLLM is published anywhere |

## Milestones

| | Delivers | Done when |
|---|---|---|
| MM1 | `pkg/mcp`: JSON-RPC, both revisions towards clients, session IDs, the upstream client with address checks, `auth: none` and `service`, config, a mock MCP server in `aigw-mock` | Claude Code, Codex and OpenCode list and call a tool of the mock through three replicas, and a killed replica loses no session |
| MM2 | The vault and `auth: user`: connect page, callback bound to the browser session, sealed storage, the single refresher, `aigw mcp connect` and `aigw mcp headers`, `aigw setup` entries | Two replicas refreshing at once keep the sign-in. Replaying another person's link is refused. Emptying Redis loses no connection |
| MM3 | The pinned catalog, `GatewayTool`, access groups, argument scanning | A changed description is held back. A denied tool is missing from the list and refused when called |
| MM4 | Events, sessions, the five levers, the four pages, metrics and spans | Ending a session closes an open stream within 2 seconds on every replica. A marker string in an argument appears in no log, span or table |
| MM5 | The authorization server for clients without a helper | Cursor, VS Code and Gemini CLI connect. The attacks of the Obsidian report and the study above are test cases, and each fails |
| MM6 | Input requests and list changes across revisions, upstream sessions | A server that elicits works for a client of each revision on different replicas |
| MM7 | The combined `/mcp` endpoint, the registry, `aigw mcp managed-settings`, the `mcp` input of `GatewayRequest` | Copilot reads the registry. A session with an unapproved server is flagged |
| MM8 | `auth: exchange` and `signed`, rate limits, the documentation | An internal server gets a token without a consent page |
