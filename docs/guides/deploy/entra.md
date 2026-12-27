---
title: Provision users and groups with Entra
icon: mdi:account-multiple-plus
---

Microsoft Entra can push users and groups to the gateway over SCIM.
A group in Entra then gives access to models without a new app role, and without a change to the app registration people sign in with.
This guide sets up the SCIM server, connects Entra's provisioning service to it, and says what a rename, a disabled account and a delete do.

You need:

- a deployment whose `admin` role Entra can reach over HTTPS, as in [Deploy on Google Cloud](google-cloud.md),
- an issuer for your tenant in `auth.issuers`,
- the right to create an enterprise application in Entra and to change the gateway's configuration.

::: tip Start with one user
Use Entra's provisioning on demand for one user before you start a full cycle.
The SCIM server follows Microsoft's documentation and RFC 7643 and 7644, and [Compatibility](../../reference/compatibility.md#identity-providers) has its test level.
:::

## What you get

- A user in the gateway for every person Entra assigns, before they sign in for the first time.
- A gateway group for every Entra group you assign, with its direct members. Every policy sees these groups in `user.groups`, next to the roles of the token.
- An account that is disabled or deleted in Entra stops working at the gateway within seconds of Entra's request, also in sessions that are signed in.

Signing in stays as it is.
People still present the token of your existing app registration, and the roles in it still count.
[Users and groups](../../understanding/users-and-groups.md) explains how a token and a SCIM user are matched to one person.

## Turn on the server

The `admin` role and `aigw all` serve SCIM under `/scim/v2/` on their address.
Set `scim.issuer` to the name of the issuer in `auth.issuers` whose people Entra provisions:

```yaml
scim:
  issuer: entra
  federation:
    issuer: "https://login.microsoftonline.com/<tenant>/v2.0"
    audience: "<application ID of the workload identity>"
    authorizedParty: "<application ID of the provisioning client>"
    clientID: aigw-scim
```

[`scim` in the configuration reference](../../reference/configuration.md#scim) lists every key.
The worker publishes the directory again after Redis lost its data, so it needs the same configuration.

Entra calls from Microsoft's networks and not from yours, so the load balancer needs a rule of its own for this path:

| Path | Methods | From |
|---|---|---|
| `/scim/v2/` and everything below it | `GET`, `POST`, `PUT`, `PATCH`, `DELETE` | The `AzureActiveDirectory` service tag |

In the Terraform of [Deploy on Google Cloud](google-cloud.md), `scim = { enabled = true }` adds it, and so does the module of [a trial beside your gateway](trial.md), which hands you the backend service for a rule of your own load balancer.
The rule gets a Cloud Armor policy of its own, which refuses a call without an `Authorization` header anywhere but at the token endpoint and limits the calls of one address.
Cloud Armor doesn't know Azure's service tags, so the policy is open to every address until you list the ranges of the tag yourself:

```hcl
scim = {
  enabled       = true
  allowed_cidrs = ["203.0.113.0/24"]   # the ranges of AzureActiveDirectory, from Microsoft's published list
}
```

Microsoft changes those ranges, so a list you set is a list you keep current.
Without one, the credential of the next section is what keeps strangers out.

The load balancer must offer TLS 1.2 and a certificate of a public authority, as the [security requirements of Microsoft's tutorial](https://learn.microsoft.com/entra/identity/app-provisioning/use-scim-to-provision-users-and-groups#security-requirements) say.
The load balancer of the Terraform does: its SSL policy starts at TLS 1.2.
With the trial module the load balancer is yours, so check its SSL policy.

## Choose how Entra authenticates

The server accepts three kinds of credential.
Use the first if your tenant offers it.

### Workload identity federation

Entra signs a short assertion, trades it at the gateway for a token that works for an hour, and sends that token with its SCIM requests.
Neither side stores a secret.
Microsoft describes the flow in [Workload Identity Federation for SCIM provisioning](https://github.com/AzureAD/SCIMReferenceCode/blob/master/Workload-Identity-Federation-for-SCIM-Provisioning.md).

1. In Entra, create the enterprise application for provisioning, choose **Workload Identity Federation** as the authentication method, and register or select a workload identity.
1. Entra shows four values. Copy them into `scim.federation`: the issuer into `issuer`, the audience into `audience`, and the authorized party into `authorizedParty`. Leave `jwksURL` empty, because the gateway finds the keys through the issuer.
1. Choose a `clientID`. Any text works: Entra has to send the same one.
1. Back in Entra, enter the client ID, the token URL `https://<admin address>/scim/v2/oauth/token` and the SCIM URL `https://<admin address>/scim/v2`, and test the connection.

The gateway checks the signature, the issuer, the audience, the authorized party and the client ID, and refuses the exchange if one differs.
The token it hands out is random, stored as a hash, and never logged.

Every answer of the token URL leaves an entry in the audit log: `scim.token.issue` for a token, `scim.token.refuse` with the reason for a refusal.
An entry names the address the request came from and the client ID, and never the assertion or the token.

The token URL answers each source ten requests a minute that it refuses and ten that get a token, and turns away the rest with status 429 and one entry `scim.token.limit`.
The two are counted apart, so that somebody without a valid assertion can't use up what Entra needs.
All IPv6 addresses of one /64 network are one source.
The gateway remembers 4,096 sources a minute, and the ones after that share one limit.
At most 100 refusals a minute go into the audit log, and the last of them says so; the log of the process has the rest.
A source is the address the connection comes from, which behind a load balancer is the load balancer, so that all callers share the two counts.
`scim.trustedProxies` tells the gateway how many addresses your proxies add to the end of `X-Forwarded-For`; it then takes the address in front of them, which is the one your outermost proxy saw.
Count what your proxies add and no more: with a number that is too high, a sender writes its own address into the header and gets a fresh limit with every request.
A proxy that adds one address counts as 1, and a load balancer that adds the sender's address and its own counts as 2.
With 0, the default, the gateway never reads the header.

### A static bearer token

```yaml
scim:
  issuer: entra
  tokens: ["gcp-sm://<project>/aigw-scim-token"]
```

Create a long random value, for example with `openssl rand -base64 48`, store it as a secret, and paste the same value into the **Secret Token** field in Entra.
To replace it, add the new secret as a second entry, change the value in Entra, and remove the old entry.
Both work while both are listed.

### The token Entra issues itself

If the **Secret Token** field stays empty, Entra sends a token it signed itself.
Microsoft's tutorial says this token "should only be used for testing", so use it for a first try and not for good.

```yaml
scim:
  issuer: entra
  issuers:
    - name: entra-provisioning
      issuer: "https://sts.windows.net/<tenant>/"
      audiences: ["8adf8e6e-67b2-4cf2-a259-e3dc5476c621"]
```

The audience is the one Microsoft documents for every application that isn't from its gallery.
The provisioning service of every Entra tenant in the world sends this same audience to a custom SCIM application.
The tenant ID in `issuer` is therefore the only thing that keeps another company's tenant from changing your users.

Know what such a token proves, and what it doesn't.
It proves that the provisioning service of your tenant sent the request.
It doesn't prove which application in your tenant the request is for: the audience is the same for every custom application, so anybody who may create an enterprise application in your tenant can point its provisioning at the gateway and write users and groups.
With a static token or with federation, only whoever holds the secret or runs the named application can do that.

The gateway refuses to start with an issuer of Microsoft that names no tenant: `common`, `organizations`, a domain name or a placeholder in place of the ID.
Copy the tenant ID from the overview page of Entra, and check it twice.

## Set the attribute mappings

Under **Provisioning**, **Attribute mapping**, Entra shows which of its attributes go into which SCIM attribute.
The gateway matches a SCIM user to a signed-in person by two attributes, in this order:

| SCIM attribute | Matches | Recommended source in Entra |
|---|---|---|
| `externalId` | The `oid` claim of the token | `objectId` |
| `userName` | The `preferred_username` claim, without regard to case | `userPrincipalName` |

::: warning Change the source of `externalId` to `objectId`
Entra's usual mapping sends `mailNickname` as `externalId`, and then people are matched by their sign-in name alone.
Change it to `objectId` before the first cycle.
:::

The object ID never changes and nobody else ever gets it.
A sign-in name can change, and can go to somebody else, and with the usual mapping that has consequences:

- A person who is renamed and disabled in one step, before they ever sent a request, still gets in with a token from before the rename.
- A new colleague who gets the address of somebody who left can get their groups until the next cycle.

With `objectId` neither can happen, because a name never matches two people whose object IDs differ.
If you change the mapping later, Entra starts a new initial cycle, and the gateway keeps every user.

For groups, keep `displayName`, `members` and `objectId` to `externalId`.
The display name is what your rules for models and budgets can use, and the object ID is the group's stable ID and the only thing that gives an admin role.

## Assign people and start

1. Under **Users and groups**, assign the groups whose members may use the gateway. Entra provisions direct members only: a group inside an assigned group doesn't bring its members.
1. Give every assigned group a display name of its own. Entra allows two groups with one name, the gateway doesn't, and the second one gets status 409.
1. Provision one user on demand and check the audit log of the gateway, `GET /api/v1/audit`: it has an entry `scim.user.create` with the SCIM client as the actor.
1. Start provisioning. Entra runs a cycle about every 40 minutes, and the first one takes longer.

`aadOptscim062020` in the tenant URL makes Entra send requests that follow the standard more closely.
The server understands both forms, and provisioning on demand ignores the flag anyway, so set it or leave it.

## Check what arrived

```bash
aigw users list
aigw groups list
aigw groups show engineering
```

`aigw users list` shows a person with the source `scim` as soon as Entra sent them, and with `both` once they also sent a request.
`aigw groups list` names the places in the configuration that use each group, and a group with `-` there gives nobody anything yet.
The **Configuration** page of the web UI, and `GET /api/v1/config`, warn about a rule that names a group nobody has, which is what a typing mistake in a group name looks like.

## Name groups in rules

A member of a SCIM group has the group's display name and its Entra object ID among their groups.
A rule can use either:

```sigil
when "engineering" in user.groups {
  models(reason: engineering_builds_with_it, names: ["*"], except: ["claude-fable-*"])
}

// The object ID stays right when the group is renamed.
when "9f6c1b1e-52d0-4a6e-8d6a-0c2f6f0f6e11" in user.groups {
  models(reason: research_evaluates_it, names: ["claude-fable-*"])
}
```

A token role and a SCIM group of the same name are the same group for these rules.

To make a SCIM group the admins, the viewers or the content readers of the gateway, name its object ID.
Its display name doesn't count there, since whoever may rename a group in Entra could make its members admins:

```yaml
auth:
  adminGroups:
    - admin                                    # an app role in the token
    - "9f6c1b1e-52d0-4a6e-8d6a-0c2f6f0f6e11"   # a SCIM group, by its object ID
```

The **Configuration** page warns when one of these lists has the display name of a SCIM group.

## Let in only provisioned people

By default everyone with a valid token is a user from their first request, as before.
To let in only the people Entra sent:

```yaml
auth:
  users:
    create: provisioned
    serviceAccounts: ["entra:<object ID of the application>"]
```

A valid token of anyone else gets status 403 with the code `account_not_provisioned`.
Applications that sign in with client credentials are never provisioned by SCIM, so list them in `serviceAccounts`.
Issuers other than `scim.issuer`, such as a CI system, aren't affected.

Switch this on after the first full cycle, or everyone waits for it.

## What a change in Entra does

| In Entra | Entra sends | At the gateway |
|---|---|---|
| A person is unassigned, falls out of scope, or the account is disabled | `active: false` | Their next request gets 403 `account_deactivated`, also in a signed-in session. History and usage stay |
| The account is enabled or assigned again | `active: true` | They get in again, with the groups they had |
| The account is deleted for good, 30 days after it was deleted | `DELETE` | The same refusal. The user stays in history, marked as deleted, so that a token that is still valid doesn't bring them back |
| A person joins or leaves a group | `PATCH` of the group's members | The group applies or stops applying within seconds, without a new sign-in |
| A person is renamed | `PATCH` of `userName` | They stay the same person once they have sent a request, or from the start with `objectId` as `externalId` |
| A group is renamed | `PATCH` of `displayName` | Rules that use the old name stop matching. Rules that use the object ID go on |
| A group is deleted | `DELETE` | Nobody has the group any more |

A rename is in the audit log as `scim.group.rename` with the old and the new name, and so is every other SCIM write, with the SCIM client as the actor.
The actor is `scim:federation` for the federation, `scim:token-1` or `scim:token-2` for a static token by its place in `scim.tokens`, and `scim:` with the `name` of the issuer for a token Entra signed itself.
Look there first when someone lost a model they had yesterday.

A replica reads the directory from Redis every two seconds.
If it can't reach Redis, it keeps the last one for five minutes and then refuses requests, as it does for budgets.

## If Entra reports a problem

- **Invalid credentials.** The answer to a wrong or missing credential is 401. Check that the secret in Entra and the reference in `scim.tokens` hold the same value, or the four federation values. The gateway's log line `scim request refused` names the reason and never the credential.
- **Status 400 for `active`.** The value has to be true or false, as a boolean or as text. A request without `active` leaves it as it was.
- **Quarantine.** Entra quarantines an application that answers many requests with errors. The audit log and the gateway's logs show what was refused. After a fix, restart provisioning in Entra.
- **Status 409 for a create.** A user with this `userName` or `externalId` exists already, or a group with this `displayName` or `externalId`; upper and lower case make no difference to a name. Entra asks for the user by the matching attribute before it creates one, so a 409 means the matching attribute in Entra's mappings isn't one the gateway can filter by: use `userName` or `externalId` for users and `displayName` for groups.
