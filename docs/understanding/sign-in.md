---
title: Sign-in without API keys
icon: mdi:key-remove
---

Most gateways hand out keys.
An administrator creates one for every person and every pipeline, sends it over some channel, and rotates it when it leaks or its owner leaves.
The key is a long-lived secret in a settings file, and it knows nothing about its owner: which team they are in today, or whether the account behind it still exists.
A company already has a system that knows all of that, and it is the identity provider.

So the gateway issues no keys for its models.
Every request carries a token of the identity provider, the same kind of token a person gets when they sign in to any other company application.
This page explains what the gateway reads from such a token, how a coding agent comes to hold a fresh one without anyone pasting it, how pipelines sign in, and what the choice gives up.

## What a token says

The token is a JWT, signed by an issuer listed under `auth.issuers`.
A replica checks its signature, issuer, audience, expiry and age, and any claim the issuer's `match` setting pins to a value.
`maxTokenAge` refuses a token that is older than a set time, whatever its own expiry says.

All of that happens in memory.
The replica holds the issuer's signing keys, so a token signed with a known key is checked without asking anybody.
Only a token with an unknown key ID waits for a fetch of the keys, and all of those share one fetch.

Two claims matter after the check.
The claim named by `userClaim` becomes the user ID, as `issuer:claim`, and the claim named by `groupsClaim` gives the first of the person's groups.
[Users and groups](users-and-groups.md) explains where the other groups come from and how a token and a SCIM user become one person.
Everything the gateway decides about a request, [model access, budgets and data rules](policies.md), follows from that ID and those groups.

Several issuers work at once.
A company can accept its own identity provider for people and the token service of its CI platform for pipelines, and the first part of the user ID keeps the two apart.

## From a browser sign-in to a request

A person runs two commands once, `aigw login` with the address of the gateway and `aigw setup`.
After that their coding agents get tokens by themselves.

```mermaid
sequenceDiagram
  participant P as Person
  participant A as aigw
  participant G as Gateway
  participant I as Identity provider
  participant C as Coding agent
  P->>A: aigw login https://ai.example.com
  A->>G: where do I sign in?
  G-->>A: issuer, client ID, scopes
  A->>I: authorization code flow with PKCE, in the browser
  I-->>A: access token, refresh token
  Note over A: the session goes into the keychain
  C->>A: aigw token
  A->>I: refresh, if less than a minute is left
  A-->>C: a current token
  C->>G: request with the token
  Note over G: checked in memory
```

### What `aigw login` does

`aigw login` knows only the address it was given.
It asks the gateway where to sign in, at `/.well-known/ai-gateway`, which answers without a token and names the issuer, the client ID of a public app and the scopes to ask for.
That document names no model.

It then runs the authorization code flow with PKCE: the browser opens at the identity provider, the person signs in the way they always do, and the browser comes back to a port on `localhost` where `aigw` waits.
No client secret is involved unless the identity provider insists on one.
What comes back is an access token and, because `aigw` asks for `offline_access`, a refresh token.

The session is kept in the keychain of the operating system, which encrypts it and unlocks with the person's login.
A machine without a browser signs in with a device code instead, and a machine without a keychain keeps the session in a file that only its owner can read, which is weaker and which `aigw` says out loud.
[Sign in without a browser or a keychain](../guides/use/headless.md) covers both cases.

By default the gateway gets the identity provider's access token.
Some issuers put the claims the gateway needs only into the ID token, and `auth.cli.token: id` makes `aigw` send that one.

### How a coding agent gets a fresh token

A token lasts as long as the identity provider says, often an hour.
A coding session lasts longer, so pasting a token into a settings file would break every session after an hour, and it would put a secret into a file.

`aigw token` prints a current token and nothing else.
It reads the session from the keychain and gets the next token from the identity provider when less than a minute is left on the old one.
A person signs in again only when the company ends the session.

What `aigw setup` writes into each program is therefore never a token.
It is the address of the gateway and a way to ask `aigw` for a token, in whatever form the program offers:

| The program can | What it is given | Programs |
|---|---|---|
| Run a command for its key and run it again later | The command `aigw token`, asked again before the token ends | Claude Code, Codex, OpenCode |
| Run a command for every request | The same command | Pi |
| Only read a variable of its environment at start | A start through `aigw run`, which puts a fresh token into that variable for this one program | Kilo Code, Zed |

The last row is the weak one.
A program that reads its key once keeps that token until it ends, so a session that runs longer needs a restart.
A program that can do none of the three, and only takes a static key typed into a form, can't be used with the gateway.

[What setup writes](../reference/client-setup.md) lists the entries for each program, and [Connect your coding agents](../guides/use/connect.md) is the guide.

## The web UI

The browser signs in at the same identity provider, with the authorization code flow and PKCE, handled by the `admin` role.
The browser gets an HttpOnly session cookie.
The session asks the directory again at every request, so a disabled person is out of the web UI as fast as out of the API.

## Pipelines and services

A pipeline has no browser and no person, and it has something better than a key: most platforms give a running job a signed token that says which job it is.
The gateway accepts those as tokens of one more issuer.

| Caller | Token | User ID |
|---|---|---|
| A CI job | The platform's own token, such as a GitHub Actions token, with `userClaim: repository` | `github-actions:<owner>/<repository>` |
| An application | A token from the client credentials flow of the identity provider | `entra:<object ID of the service principal>` |

Nothing is stored for the pipeline anywhere.
The issuer entry pins the organization with `match`, so a token of somebody else's repository at the same platform is refused, and it can give every caller of that issuer a fixed group such as `ci`.
Rules then treat the pipeline like a person: an access rule grants it models, by its group or by its ID, and a budget rule gives it a limit.

When users come from SCIM alone, with `auth.users.create: provisioned`, a pipeline would be a stranger, since the identity provider doesn't send applications by SCIM.
`auth.users.serviceAccounts` lists the IDs that are let in anyway.

The commands of `aigw` that ask the gateway's own API, such as `aigw usage`, read a pipeline's token from `AIGW_TOKEN` in place of a person's session.

### Machines that sign their own tokens

Some servers have no platform that vouches for them: a container on a storage box at home, a machine in a network no identity provider reaches.
Such a server makes a key pair, keeps the private key, and signs a token of a few minutes for itself.
The gateway's configuration holds the public key under `auth.issuers[].keys`, and a token is accepted when its signature fits that key.

This keeps the rule that the gateway holds no secret of a caller.
What is in the configuration can check a signature and can't make one, so a copy of the file lets nobody in.
The one secret is the private key, and it never leaves the machine that uses it.

It is weaker than a platform's token in one way: nobody but the machine says who it is, so whoever takes its private key is that machine until the key is gone from the configuration.
That is why `maxTokenAge` is required for these issuers and capped at an hour, why a token without `iat` or `exp` is refused, and why the signature can never be a shared-secret one.
Removing the key from the configuration locks the machine out as soon as the gateway has loaded the file.

Use a platform's own token where there is one, and this where there is none.
[Let a server sign in with its own key](../guides/use/own-key.md) has the steps.

## The same sign-in for MCP

The gateway accepts the same token for MCP servers as for models, checked by the same verifier.
A program asks `aigw` for the header whenever it connects, and the person never signs in a second time.
What the MCP server itself gets is a different credential, never the person's token; [How the MCP gateway works](mcp-gateway.md#signing-in-to-a-server-as-the-person) explains that side.

## Why there are no virtual keys

The gateway has no virtual keys, for three reasons.

A key outlives what it stands for.
A token ends within the hour and can only be renewed while the account exists, so removing a person at the identity provider removes their access without anybody thinking of the gateway.
A key keeps working until somebody remembers it.

A key is also a thing to store, on both sides.
The person keeps it in a file, and the gateway keeps a table of keys that every request has to be checked against.
That table is how a database gets onto the request path, which the gateway avoids for the reasons in [The parts and what each one does](architecture.md).
A token is checked against a public key in memory.

And a key carries no groups.
Whoever creates it has to say what it may do, and has to change that when its owner changes teams.
A token brings the groups of the person as they are today.

## What this gives up

Tools that can only hold a static key don't work, and that includes some editors and many small scripts.
A script can still call `aigw token` or read the variables `aigw setup --env` prints, but it has to be started with a current token.

A token can't be taken back.
Somebody who loses a role of the token keeps it until the token ends, and `maxTokenAge` bounds how long that can be.
For the cases that can't wait, an administrator blocks the person, which stops their next request on every replica within seconds, even with a valid token.
[Users and groups](users-and-groups.md#how-a-change-arrives) says how fast each kind of change arrives.

The token is a secret while it lives.
`aigw token` prints one to anybody who can run it as that person, and it lets its holder act as them at the gateway until it ends.

The identity provider has to cooperate.
It needs an app registration for the gateway, a public client for the command line, and for a machine without a browser the device code flow.
The first issuer and its first audience are what people sign in with unless `auth.cli` and `auth.login` say otherwise, and [Configuration](../reference/configuration.md) lists those settings.
