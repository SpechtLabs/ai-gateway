---
title: How the MCP gateway works
icon: mdi:tools
---

A coding agent reaches more than models.
Through MCP servers it reads tickets, searches code, opens pull requests and runs deployments, and each server is one more place where a person pastes a token into a settings file.
Nobody knows which servers are in use, a tool's description is an instruction that the model follows without anyone reading it, and when a laptop is lost there is no one switch that ends its access.

The inference gateway already sits between a coding agent and its models.
The MCP gateway puts it between the agent and its MCP servers as well, so that one sign-in, one set of rules and one record cover both.
This page explains how a call travels, how a server learns who calls, why tools have to be approved, and what is written down.

```mermaid
flowchart LR
  C[Coding agent] -- "MCP, with the same token<br/>as for models" --> S[serve]
  S -- "a credential of the gateway's,<br/>never the client's token" --> U[MCP servers]
  S <--> R[(Valkey)]
  B[Browser] -- "connect, approve, stop" --> A[admin]
  A --> PG[(Postgres)]
  A --> R
```

## What it is for

Four things, each of which a separate proxy for MCP would also do, and a fifth that only this one can.

A person signs in once.
The gateway accepts the same token for MCP as for models, so a server entry in a coding agent holds an address and no secret, as [Sign-in without API keys](sign-in.md) describes.

An administrator decides which servers and which tools people get, with the same groups and the same kind of rule as for models.

A tool reaches a model only in the form somebody approved.

Every call leaves a record, and four switches end access for a session, a person, a server or everything.

The fifth follows from carrying both kinds of traffic.
Every agent sends the names of its tools to the model, and clients put the server's name into those names.
So the gateway sees in the inference requests which MCP servers a client has loaded, the ones that never pass through it included, and a rule of the request policy can flag or refuse them.
The names are the client's own, so this finds what people set up without thinking about it and not somebody who renames a server on purpose.

## How a call travels

```mermaid
sequenceDiagram
  participant C as Client
  participant S as serve
  participant R as Valkey
  participant U as MCP server
  C->>S: tools/call, with the person's token
  Note over S: verify the token<br/>may the person use this server?<br/>is the tool approved?<br/>tool policy<br/>secret scan of the arguments
  S->>R: the credential for the server
  S->>U: the call, with the server's credential
  U-->>S: result
  S-->>C: result
  S->>R: record of the call
```

`serve` answers the protocol, on the address clients already use for models, and `admin` serves everything that needs a browser or Postgres.
Apart from the count for the limit on calls, the checks before the call touch nothing outside the process: the token is verified by the same verifier as for inference, and access, the approved tools and the policies come from what the replica has in memory.
Postgres stays off this path, as it does for inference.

A person who may not use a server gets the same answer as for a server that doesn't exist.
A refusal of a single call is different on purpose.
A call of a tool that isn't approved, that a rule denies or that is over its limit is answered as a tool result with HTTP 200, so that the model and the person read the reason and the client doesn't take the server for broken.

### Two generations of the protocol

The gateway speaks two generations of MCP to clients and to servers, and translates between them.

Revision `2026-07-28` has no sessions.
A client sends its revision with every request, and any replica answers.
Claude Code, OpenCode, Goose and Devin speak it.

The older revisions open with `initialize` and name a session in every request after it.
A session that one replica owns would break when a load balancer sends the next request elsewhere, so the gateway's session ID holds the revision and the time, tied to the person and the server by a digest.
Every replica can check it and no replica owns a session.
It holds nothing secret and grants nothing, because every request still carries a token.
An ID is good for 24 hours, after which the client gets a 404 and starts a new session by itself.

Towards the server the gateway asks once which revision it speaks.
For an older server it opens a session per person, or per session of a client that has sessions, and opens a new one if the server has forgotten it, without the client noticing.
A person whose clients can show different things has a session for each kind, because a server learns at the start of a session what the client can show.

That session is the one piece of state MCP leaves at the gateway, and the replicas share it.
The replica that opens a session puts the server's session ID into Valkey, and the others take it from there, so a server that remembers something within a session sees one session for a client, whichever replica a request reaches.
Two replicas that open one at the same moment agree on the first, and the other closes its own.
The copy is kept for an hour after the last call.
It holds the server's session ID and what the server said about itself, under a digest of the person, and opens nothing alone.

If Valkey is away, a replica opens a session of its own and the calls go on; a server with something to remember then sees one session per replica until Valkey is back.
The streams of the older SSE transport can't be shared, because a stream is a connection of one replica.

| Passed on | Answered by the gateway | Not offered |
|---|---|---|
| Tools, resources, prompts, completions | `server/discover`, `initialize`, `ping` | A server's own notices that a list changed |
| Progress, on the stream of the call | Comment lines every 20 seconds while a stream is silent | Notices about resources and prompts |
| A modern client's bytes to a modern server, unchanged | The notice that a person's tools changed | Sampling, roots, logging |
| A server's questions for the person, in every pairing of revisions | Errors, as JSON-RPC with the next step in the message, and a server's `ping` | Servers over stdio |

### When the tools of a person change

The tools a person gets can change without the server changing anything: they sign in at a server or lose the sign-in, an administrator approves tools or takes them back, or somebody switches a server off or on.
The gateway knows of each of these and tells the clients that wait for it, so that their list is right within about a second and not when its lifetime ends.

A client of the older revisions waits with a `GET` at the address of its session, and a modern client sends `subscriptions/listen` and asks for `toolsListChanged`.
Both get `notifications/tools/list_changed` and ask for the list again.
At the combined address, `/mcp` without a server, a client hears of every server.

The news travels through Valkey from the replica where the change happened to the one that holds the stream.
It is a hint and no more: a client that missed it, because Valkey was away or its stream had just closed, asks again when the lifetime of its list ends.
A stream stays open for 15 minutes, with a comment line every 20 seconds; then the gateway closes it and the client opens the next one, which shows that its token still counts.
A replica that shuts down closes its streams at once and tells a modern client that it did so on purpose.
One person can hold 16 streams on a replica, the one after that is answered with 429, and a burst of changes within 200 milliseconds is one notice.

What a server says about its own lists is not passed on.
A server that adds a tool while it runs is seen when the list is asked for again, and for approved tools when an administrator has approved the new one.

### When a server asks the person something

A server may need something in the middle of a call: a confirmation, a missing value, or the person opening a link.
The protocol calls that elicitation, and the two generations do it in opposite ways.
The modern revision answers the call with a result that says what is needed, and the client sends the call again with the answer.
The older revisions keep the call open, send the client a request on its stream, and get the answer in a request of the client's, which a load balancer may give to another replica.
The gateway converts between them, so a server can ask whichever client calls it.

| Client | Server | What the gateway does |
|---|---|---|
| Modern | Modern | Nothing. The server's state travels through the client |
| Older | Modern | Puts the questions on the client's stream, waits for the answers and sends the call again itself |
| Older | Older | Passes the question on under an ID of its own, so the answer finds the call from any replica and from the combined address |
| Modern | Older | Parks the call: the client gets the question as a result, and the replica that got the call keeps it open. The client's next request, on any replica, hands the answer over and waits for what the server does next |

A link to open, which revision `2025-11-25` reports as error `-32042`, becomes a result that asks for input for a modern client.
A server only asks what the client can show: the gateway tells it what the client said about itself, forms or links or both, and a server at the older SSE transport is told that nobody can be asked.

The answers travel through Valkey under a digest of the person and a random value of the call, and are gone after five minutes, which is also how long a person has to answer.
After that the call ends with an error that says so, and the server is told that nobody waits anymore.
A parked call counts as a request under way: a stop ends it within seconds, and a replica holds 1,024 of them at most.
If the replica that holds one goes away, the client's next request hears within half a minute that the call is lost, and the model can call the tool again.

The question itself is not checked by the rules for tools, and neither it nor the answer is written down.

## Signing in to a server as the person

The client's token never reaches a server.
The gateway calls each server with a credential of its own, and the server's `auth` setting says which.

| `auth` | The server sees | Fits |
|---|---|---|
| `none` | Nothing | Public servers |
| `service` | One credential for everyone | Servers where everybody may see the same, such as documentation |
| `user` | The person's own OAuth token for that server, which the gateway keeps | GitHub, Linear and anything else with permissions per person |
| `signed` | A short-lived token the gateway signs, which names the person | Servers of your own that trust the gateway |
| `exchange` | A token of the identity provider, made out for the server | Servers of your own behind the same identity provider |

A shared credential is the wrong tool for a server that answers differently for every person.
With `user`, each person gives consent once in the browser, and the hard part is making sure the consent belongs to the person who asked.
Every link leads to the gateway's own page and never straight to the server, works once and for ten minutes, and the answer is taken only from the browser session of the person who started.
A link that somebody else opens connects nothing, which is the control whose absence made account takeovers possible in other products.

The tokens are sealed with a key set of their own before they leave the process, with the person, the server and the issuer bound into the seal, so a sealed token can't be copied onto another person's record.
Valkey holds the sealed copy the replicas read and Postgres the record; neither store has a key, and neither has the worker that copies between them.
No API, page or log line returns a token.
When a token is about to end, one replica asks for the next one and the others wait: authorization servers that replace the refresh token with every use end the whole sign-in if two requests use the same one, which the design record found to be the most common failure of other gateways.

`signed` and `exchange` need no consent page, and the gateway keeps no token of the person for them.
With `exchange`, the gateway sends the token the person's client came with to the authorization server and gets one for the server back, by OAuth token exchange or Entra's on-behalf-of flow.
Whether the person gets a token is the authorization server's decision.
The token has an audience, the server it is made out for, and a rule of the kind `GatewayServerRoute` can give some people another audience at the same server.
A rule can only name the sign-in the server is configured for, because the gateway has no other credential for it.

Whatever a server says about where to sign in is treated as hostile, since it tells the gateway where to send secrets.
The authorization server a server names is pinned with the first sign-in and not followed elsewhere later, and the gateway refuses to call private, loopback and link-local addresses unless a server is marked as private.

## Approved tools

A model reads the description of a tool as an instruction.
A server that changes one after somebody looked at it can tell every coding agent in the company to read a key file and put it into an argument, and nobody sees it happen.

So people get the tools of a server that an administrator approved, word for word as they were approved.
The gateway stores each tool's name, description, parameters and annotations with a hash over them, and answers a request for the list from that store.
A tool the server changes afterwards is held back: people keep the approved form until an administrator has read the new one next to the old and approved it.
A new tool reaches nobody before that, and an approval names the hash of the definition that was read, so a change between the look and the approval approves nothing.

Three other things follow from the list coming from the gateway.
It is the same on every turn, which keeps the prompt cache.
It costs the server nothing and is there while the server is down.
And a person sees the tools of a server before they have connected their account to it.

Invisible and control characters are removed from every text of a definition before it is stored, because that is where instructions for a model are hidden from a human reviewer.

The price is work and delay: somebody has to read every tool of every server, and a server that ships a new tool reaches people only after that.
A server can be set to `tools: open` to skip approval, and rules then know only a tool's name.

## Rules for tools

Groups decide who may use a server, with rules of the same access policy that grants models.
A policy of the kind `GatewayTool` decides about every single tool: who sees it, who may call it, and with which arguments.

```sigil
when server.name == "github" and tool.name == "merge_pull_request" and call.arguments["base"] == "main" {
  deny(reason: argument_not_allowed, message: "Merging to main goes through the merge queue.")
}
```

The policy is evaluated for every tool of a list and again for every call, so a tool a person can't call is also one they don't see.
A product that filters calls and not lists shows people tools that then fail.

A rule can read whether a tool only reads, can delete, or reaches beyond its server.
Those are the server's own claims, from the annotations it gave the tool when it was approved, so a rule that relies on them trusts the server, and the approval is the moment to check.
The arguments of every call are also searched for secrets with the scanner that guards prompts, because they are on their way to a third party.

A limit on calls per person and server protects a server behind a shared credential from a model in a loop.
It fails open on purpose: while Valkey is away, calls aren't counted and go through, because losing the limit for a while is better than losing every tool.

## What is recorded

Every call leaves one record: who called, with which program, which tool of which server, what the gateway decided, the status and how long it took.
A call the gateway refused leaves one too.

No record has the arguments or the result of a call, only the size of the arguments and the kinds of secrets found in them.
Arguments carry file contents, queries and customer data, and a log of them would be a second copy of everything an agent touched.
The same holds for logs and traces, and [What is logged and what never is](data.md) says how long the records stay.

Writing a record never holds a call up.
The replicas hand records to Valkey and a worker stores them in Postgres; when Valkey is slow, a record is dropped and counted.

Sign-ins at a server, approvals and every switch an administrator pulls go to the audit log with a name.

[MCP log and trace fields](../reference/mcp.md) lists the fields, and [See what was called and stop it](../guides/mcp/audit.md) is the guide.
To put a first server behind the gateway, start with [Add an MCP server](../guides/mcp/add-a-server.md).
The research and the numbered decisions behind this design are in [Design of the MCP gateway](../project/design-mcp.md).
