---
title: Let people sign in to a server as themselves
icon: mdi:account-key
---

Use this guide for a server that answers differently for every person, such as GitHub or Linear, and for a server of your own that needs to know who calls.
A shared credential is the wrong tool for both.

There are three ways for a server, and each is a value of `auth`:

| `auth` | Use it when | The person does |
|---|---|---|
| `user` | The server has an authorization server of its own | Gives their consent once, in the browser |
| `signed` | The server is yours and can check a token against the gateway's keys | Nothing |
| `exchange` | The server is yours and trusts your identity provider | Nothing |

The last section is about the other direction: a program that signs in at the gateway without `aigw`.

## Before you start

- A server under `mcp.servers`, as in [Add an MCP server](add-a-server.md).
- For `user`: a key for `mcp.vault`, made with `openssl rand -base64 32` and kept in your secret store. Use another key than `sealing` has: that one protects content that travels through clients, this one protects credentials.
- For `exchange`: a client for the gateway at your identity provider, allowed to exchange tokens.

## Let each person give their consent

With `auth: user` each person gives their consent once, in the browser, and the gateway calls the server with that person's token from then on.

1. Set `auth: user` on the server and add the vault:

   ```yaml
   mcp:
     servers:
       github:
         url: "https://api.githubcopilot.com/mcp/"
         title: GitHub
         description: Issues, pull requests and code search.
         auth: user
         oauth:
           clientId: Iv1.example
           clientSecret: "gcp-sm://mcp-github"
           scopes: [repo, "read:org"]
     vault:
       active: "2026-12"
       keys:
         - { id: "2026-12", secret: "gcp-sm://mcp-vault-2026-12" }
   ```

2. Decide whether you need the `oauth` block.
   Everything under it is optional.
   The gateway finds the server's authorization server the way the protocol describes: it calls the server without a token and follows the `WWW-Authenticate` header and the two metadata documents.
   It then acts as the first of these that works:

   1. The client you registered, if `oauth.clientId` is set. Enter `<dashboard address>/auth/mcp/callback` as its redirect address.
   1. Its own client metadata document at `<dashboard address>/oauth/client.json`, if the authorization server reads such documents and the dashboard has `https`.
   1. A client it registers itself, if the authorization server allows dynamic registration.

3. Set `oauth.resource: none` for an authorization server that refuses the `resource` parameter, as Entra ID does, and `oauth.metadataUrl` for a server that doesn't say where its authorization server is.

4. Roll the configuration out to the `serve` and the `admin` role alike, since both read the vault.

What the gateway found is pinned with the first sign-in.
A server that later names another authorization server is not followed there.

Some authorization servers delete a client that registered itself after a while.
The gateway notices that when it renews a token: it drops its registration, marks the sign-in as ended, and registers again with the next consent.
A client you entered yourself is never dropped.
Correct `oauth.clientId` or the secret, and the gateway uses the corrected client after a restart, also for the sign-ins people already have.

### What people see

Until a person has connected, their coding agent sees one tool on that server, named `connect`.
Calling it, or anything else there, returns a link to the gateway's web UI.
The page behind the link says who is signed in and asks before it sends the person on to the server.
After the consent the browser comes back to the gateway, which takes the answer only from the browser session of the person who started: a link that somebody else opens connects nothing.
A link works once and for ten minutes.

People see their servers under **Tools** in the web UI, or in a terminal:

```console
$ aigw mcp get
NAME      STATUS         ADDRESS                              TITLE
github    not connected  https://ai.example.com/mcp/github    GitHub
handbook  ready          https://ai.example.com/mcp/handbook  Engineering handbook

Connect your account with `aigw mcp connect github`.
$ aigw mcp connect github
```

`aigw mcp disconnect github` deletes the sign-in at once and asks the server to stop accepting it.
Not every authorization server has a way to hear that.
The command and the page both say whether it did, because a consent the server still lists is something only the person can remove there.

When a server stops accepting a sign-in, for example because the person removed the gateway in their account settings there, the page shows it as ended and the agent gets the link again.

### What the gateway keeps

The gateway seals every person's tokens with the keys of `mcp.vault` before they leave the process.
The seal is XChaCha20-Poly1305, with the person, the server and the issuer bound into it.
Redis holds the sealed copy the replicas read, and a worker copies it to Postgres within a second.
Neither store, nor the worker, has a key.

A replica reads the token from Redis for every call and keeps none in memory, so a disconnect takes effect with the next call on every replica.
When a token is about to end, one replica asks for the next one and the others wait for it.
Authorization servers that replace the refresh token with every use end the whole sign-in if two requests use the same one, so the gateway never does.

If Redis loses its data, the worker puts the sign-ins back from Postgres.
A sign-in that was removed stays removed.
Without the `worker` role and Postgres, a Redis that loses its data costs every person one new consent.

Every sign-in that comes back from a server goes to the audit log, also the ones that didn't work: a person who said no, a server that refused, and a link somebody else tried to use.
[MCP log and trace fields](../../reference/mcp.md#audit-log) lists the entries.

### Change the vault key

1. Add the new key to `mcp.vault.keys`, make it `active`, and keep the old one in the list.
2. Roll that out to the `serve` and the `admin` role alike, since both open what the other sealed.
3. Wait for the `admin` role to seal every stored sign-in with the active key.
   It does so once at its start and every hour after that.
   A pass that changed something logs `sealed MCP sign-ins with the active key` with `entriesByKey`, the number of sign-ins each key still seals.
4. Take the old key out of the list when it no longer appears there.

A sign-in that is sealed with a key you removed too early can't be opened by anyone.
The person it belongs to connects again.

## Tell a server who calls

A server of your own often needs to know who calls, and nobody should have to sign in for that a second time.
Two kinds of `auth` do it without a consent page and without the gateway keeping a token of the person's.
Which one fits depends on what the server can check.

| | `signed` | `exchange` |
|---|---|---|
| The server gets | A token the gateway signs, valid for five minutes | A token of your identity provider, made out for the server |
| The server trusts | The gateway's public keys | The identity provider, as it does already |
| Works for a program that [signed in at the gateway by itself](#let-programs-sign-in-at-the-gateway-by-themselves) | Yes | No: it has no token of the identity provider |
| You configure | Nothing at the identity provider | A client for the gateway there, allowed to exchange |

### Send a token the gateway signs

1. Set `auth: signed`:

   ```yaml
   mcp:
     servers:
       wiki:
         url: https://wiki.example.com/mcp
         auth: signed
         signed:
           groups: true
   ```

   Every call then carries a new JWT as `Authorization: Bearer`, signed with ES256.
   `signed.groups: true` adds the person's groups, and `signed.audience` replaces the server's `url` as the audience.

2. Make the server check the signature against the keys at `<gateway>/.well-known/jwks.json`, which is a JSON Web Key Set and needs no sign-in.

3. Make it check `iss` and `aud` too.
   A token for another server of yours is signed with the same keys.

4. Make it load the keys again when a token names a key it doesn't know, which libraries for JWTs do by themselves.

[MCP log and trace fields](../../reference/mcp.md#claims-of-a-signed-token) lists the claims.

You configure no key, and there is none to rotate.
Every replica makes its own key pair when it starts and keeps the private half in memory.
It publishes the public half through Redis, so that whichever replica a server asks hands out the keys of all of them.
A replica replaces its key once a day.

While Redis is away, a replica hands out its own key and the others it saw last.
A Redis that comes back empty has every key again within ten seconds, which is how often a replica says which key it signs with.
Until then a server may refuse the tokens of a replica whose key it can't find, and the call fails with the server's 401.
A replica that starts during that time signs with a key the others can't hand out, so a server may refuse its tokens until Redis is back.

### Exchange the person's token

1. Set `auth: exchange` and name the token endpoint of the authorization server:

   ```yaml
   mcp:
     servers:
       wiki:
         url: https://wiki.example.com/mcp
         auth: exchange
         exchange:
           tokenUrl: https://sso.example.com/oauth2/token
           clientId: ai-gateway
           clientSecret: gcp-sm://mcp-exchange
           audience: https://wiki.example.com
   ```

   The gateway sends the token the person's client came with to the authorization server and gets one for the server back.
   That is [OAuth 2.0 Token Exchange](https://www.rfc-editor.org/rfc/rfc8693), with the person's token as the subject token.
   The person is not asked, and whether they get a token is the authorization server's decision.

2. For Microsoft Entra ID, use its [on-behalf-of flow](https://learn.microsoft.com/entra/identity-platform/v2-oauth2-on-behalf-of-flow) in place of the block above:

   ```yaml
   mcp:
     servers:
       wiki:
         url: https://wiki.example.com/mcp
         auth: exchange
         exchange:
           flow: on-behalf-of
           tokenUrl: https://login.microsoftonline.com/<tenant>/oauth2/v2.0/token
           clientId: <the gateway's app>
           clientAssertion: gcp-id://api://AzureADTokenExchange
           scope: api://<the server's app>/.default
   ```

   `clientAssertion` proves that the gateway is that app without a secret: here with the identity of the gateway's Google service account, which the app has to trust as a federated credential.
   `clientSecret` takes a [reference](../../reference/configuration.md#rules-for-the-whole-file) to a secret where nothing else works.
   The app needs the server's permission granted, with consent given by an administrator, because nobody is there to consent.
   The token people come with has to be one for the gateway's app, which is the case when `aigw login` asks for an access token.

A replica keeps the token it got in memory until a minute before it ends, per person and server, and asks again when the person signs in anew.
Nothing of it is written to Redis or the database.

Three things follow from the gateway keeping no token of the person:

- A program that [signed in at the gateway by itself](#let-programs-sign-in-at-the-gateway-by-themselves) can't use such a server, and neither can the web UI, because neither carries a token of the identity provider. The answer says so.
- For pinned tools, look at the server with `aigw mcp review <server> --check`. The button in the web UI can't.
- The gateway doesn't look at such a server by itself. A changed tool is noticed at the next look somebody starts.

No test of ours has run this against Entra ID or another real authorization server, only against the fake one of [the local stack](try-locally.md).

### Give a group another token audience

The server's `auth` setting applies to everyone.
A rule of the kind `GatewayServerRoute` states the sign-in for some people, and for a server with `auth: exchange` it can name another audience for their token.

1. Add the rule to `policies/server/main.sigil`, which has no rule and this one as a comment:

   ```sigil
   policy gateway.server: GatewayServerRoute@1

   when server.name == "deploy" and "sre" in user.groups {
     via(reason: act_as_the_person, auth: "exchange", audience: "api://deploy")
   }
   ```

   With it, a call of somebody in `sre` reaches the server `deploy` with a token made out for `api://deploy`, and everybody else gets the audience of the configuration.

2. Name the `auth` the server is configured for.
   A rule can only name that one, because the gateway has no other credentials for the server.
   A rule that names another `auth`, or an audience for a server without `auth: exchange`, refuses the call for the people it applies to.

3. Make two rules that apply to the same server and person agree.
   If they disagree, the call is refused too.

4. Run `aigw config validate --config aigw.yaml`, which reports a rule that names a sign-in the server isn't configured for.

## Let programs sign in at the gateway by themselves

Some programs can't run the helper that `aigw setup` writes, and some people don't have `aigw`.
For them the gateway can do what an MCP server of the open internet does: answer the program's first request with where to sign in, ask the person in the browser, and hand the program a token.
The program needs nothing but the server's address, `<gateway>/mcp/<server>`.
This is off until you turn it on, and it needs `store.postgres`.

1. Turn it on:

   ```yaml
   mcp:
     clients:
       signIn: true
   ```

2. Decide which programs may ask.
   A program has to be one the gateway can tell apart, because the page that asks the person names it.
   There are three ways, and the page says which one applies:

   | How the gateway knows it | What it takes | What the page says |
   |---|---|---|
   | You entered it under `mcp.clients.known` | Its `id`, a `name` and the addresses it may be answered at | "An administrator of this gateway added it." |
   | It publishes a document about itself and uses the document's `https` address as its ID | Nothing. On unless `mcp.clients.documents` is `false` | "It describes itself at `<host>`, and the gateway read that page." |
   | It registered itself | `mcp.clients.registration.enabled: true` | A warning that nobody checked its name |

   ```yaml
   mcp:
     clients:
       signIn: true
       keep: 168h
       known:
         - id: acme-editor
           name: Acme Editor
           redirects: ["http://127.0.0.1/callback", "acme-editor://oauth"]
       registration:
         enabled: true
   ```

   Newer programs publish such a document, VS Code among them.
   Gemini CLI and older programs register themselves, which is why registration exists and why it is off by default: a program that registers itself picks its own name.
   The gateway therefore only lets it be answered on the person's own computer, at `localhost` or `127.0.0.1`, or at an address you listed under `mcp.clients.registration.redirects`.

3. Set how long a yes lasts with `mcp.clients.keep`.
   Without it that is 30 days where the identity provider sends its users by SCIM, and 12 hours where it doesn't.
   The difference is what the gateway can know: with SCIM it hears that somebody left or changed groups, and without it only a new sign-in tells.

4. Try each program once.

A program then goes through these steps, all of them part of the MCP specification:

1. It sends a request without a token, and the gateway answers `401` with the address of a document that names the gateway as the place to sign in.
2. It opens the browser at the gateway. A person who is not signed in to the web UI signs in at the identity provider first.
3. The gateway's own page says which program asks, which server it wants, where the answer goes and how long a yes lasts. The person allows it or doesn't.
4. The program gets a token that works at this one server, as this one person, for an hour, and a second one to renew it with.

Everything else stays as it is for a program with the helper.
Access groups, approved tools, policies, the person's own sign-in at the server, the record of calls and the four switches under [Stop something now](audit.md#stop-something-now) apply to the person, whichever way their program signed in.
The token is of no use for models, for the web UI or at another server.

### Which addresses a program may be answered at

The gateway never sends a browser to an address a program didn't register.
A request from a program it doesn't know, or with such an address, ends on a page of the gateway that says so, and the program hears nothing.

The port of an address on the person's own computer doesn't count, because such programs listen on another one at every start.
Every other address has to match what the program sends letter for letter.

### What the gateway checks later

Whatever the time of `keep`, the gateway checks at every renewal, once an hour, that the person is neither blocked nor deactivated and may still use the server, and it checks a block on every single request.

People see what they allowed under **Tools**, **Programs**, and with `aigw mcp programs`, and remove one there or with `aigw mcp forget <id>`.
What the program holds stops working within seconds.
Admins do the same on a person's page, and the audit log has both the yes and the removal.
`aigw mcp disconnect --user <id>` removes all of a person's programs at once, or the ones for one server.

### What the gateway keeps for a program

The gateway signs nothing and holds no key for this.
A token is a random string, and the gateway keeps only its SHA-256 digest: the hourly token in Redis, the one for renewals in Postgres.
Somebody who reads either store can't use what they find.

A token for renewals works once.
The gateway gives a new one with every renewal, and takes the old one for 60 seconds more, so that two windows of one program that renew at the same moment both go on.
After that an old one means it was copied, and the gateway ends everything the person allowed with that answer.

If Redis is away, a replica goes on taking the tokens it has seen in the last 5 minutes, and answers `503` to the others.
If Postgres is away, renewals answer `503`, and no program is told to sign in again.

### Why it is off by default

The flow follows the MCP authorization specification and is [conformance-tested](../../reference/compatibility.md#mcp).
It is off by default so that an entry from `aigw setup` keeps using its helper: a program that is offered a sign-in with a `401` may prefer it.
Turn it on when you have programs that have no helper.

## Check that it worked

1. For `user`: run `aigw mcp connect <server>` yourself, finish in the browser, and see `ready` in `aigw mcp get`.
   `aigw mcp connections <server>` lists who has a sign-in there, as a viewer.

2. For `signed` and `exchange`: call a tool of the server through the gateway and look at what the server received.
   [Try the MCP gateway locally](try-locally.md#see-who-a-server-is-told-calls) does that with a tool that returns the token it got.

3. For a program that signs in by itself: add the server's address to the program, say yes on the gateway's page, and find the program in `aigw mcp programs`.

4. In every case, `aigw mcp calls <server>` lists the calls with what the gateway decided.

## Related

- [`mcp`](../../reference/configuration.md#mcp) lists every key under `oauth`, `signed`, `exchange` and `vault`.
- [GatewayServerRoute](../../reference/policies/gateway-server-route.md) lists the inputs and the decision of the kind.
- [How the MCP gateway works](../../understanding/mcp-gateway.md#signing-in-to-a-server-as-the-person) explains why the client's token never reaches a server.
- [Use MCP servers through the gateway](../use/mcp.md#let-a-program-sign-in-by-itself) is what a person does with a program that signs in by itself.
