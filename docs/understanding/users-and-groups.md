---
title: Users and groups
order: 15
icon: mdi:account-group
---

The gateway has no user database that someone fills in.
A person is whoever presents a valid token of a configured issuer, and what they may do follows from their groups.
This page explains where users and groups come from, how a token and a SCIM user become one person, and how fast a change in the identity provider arrives.

## Who is a user

A user ID is `issuer:claim`: the `name` of the issuer in `auth.issuers` and the value of its `userClaim`.
For Entra that claim is `oid`, the object ID, which stays the same when a person changes their name or address.
The `nameClaim`, for Entra `preferred_username`, is what people and admins see, and what a rule with `user:` may name in place of the ID.

Three kinds of caller sign in this way:

| Caller | Token | User ID |
|---|---|---|
| A person | An Entra access token for the gateway's application, with `oid` and `preferred_username` | `entra:<object ID>` |
| An application | A token from the client credentials flow. It has no `preferred_username`, and its `oid` is the object ID of the service principal | `entra:<object ID>` |
| A CI job | The platform's own token, such as a GitHub Actions token, with `userClaim: repository` | `github-actions:<owner>/<repository>` |

Several issuers work at once, and the first part of the ID keeps their users apart.

With `auth.users.create: signIn`, the default, the first request with a valid token makes the user.
With `provisioned`, the identity provider has to send the person by SCIM first, and a valid token of anyone else is refused; `auth.users.serviceAccounts` exempts applications and CI.

## Where groups come from

A person's groups are the union of three sources:

- the claim named by `groupsClaim`, for Entra the app roles in `roles`,
- the fixed `groups` of the issuer, which everyone of that issuer has,
- the SCIM groups the person is a direct member of, each under its display name and under its Entra object ID.

`modelAccess`, budgets, policies and the admin roles all read this one list, so a rule doesn't say where a group comes from.
A rule that names the object ID survives a rename of the group, and a rule that names the display name is easier to read.

## One person, one user

A token and a SCIM user are the same person when, in this order,

1. the token's user claim equals the SCIM `externalId` or `userName`, or
1. the token's name claim equals the SCIM `userName` or work email, compared without regard to case.

The first rule matches when Entra maps `objectId` to `externalId`.
The second matches Entra's usual mapping, which sends the user principal name as `userName`: it's the `preferred_username` of the token.
Every replica makes this match for every request, from the directory it has in memory, so it makes no difference whether the person signed in first or SCIM sent them first.
There is never a second record to merge: usage and budgets are always counted under the ID of the token, and the SCIM user only adds groups and the active flag to it.

An application that signs in with client credentials has no name claim, so only the first rule can match it, and SCIM doesn't send applications anyway.

## How a change arrives

The `admin` role answers SCIM, writes each change to Postgres with an entry in the audit log, and publishes the whole directory to Redis within about a second.
For 5,000 users in 300 groups that document is about 750 kB.
Replicas of `serve` and `admin` load it every two seconds, so a disabled account or a new membership applies within a few seconds of the identity provider's request, on every replica, without a new token.
Entra itself runs a cycle about every 40 minutes, which is the larger part of the wait.

No request reads Postgres for this.
A lookup in the loaded directory takes about a third of a microsecond on a laptop, in the benchmark next to the code.

The cookie session of the web UI holds what the token said at sign-in and asks the directory again at every request, so a disabled person is out of the web UI as fast as out of the API.

If Redis loses its data, the worker publishes the directory again from Postgres within a minute.
A replica that can't reach Redis keeps the directory it has for five minutes and then refuses requests, which is the rule for all shared state.
A replica that starts doesn't report ready until it has loaded a directory.

## Disabled and deleted

`active: false` refuses the person with status 403 and the code `account_deactivated`.
Their usage, their sessions in the history and their memberships stay, and `active: true` brings them back as they were.

A `DELETE` does the same and removes the memberships.
The user stays as a deleted record, for two reasons: history keeps a name for the ID, and a token that hasn't expired yet must not create the person again.
A new create with the same `userName` or `externalId` brings the record back under the SCIM ID it had.

An admin's block in the web UI is separate from both.
It has its own code, `account_blocked`, and Entra can't lift it.
