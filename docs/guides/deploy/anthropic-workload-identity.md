---
title: Sign in to Anthropic without an API key
icon: mdi:key-remove
---

Anthropic can trust the platform the gateway runs on.
The gateway then shows Anthropic a signed identity token, gets back a token that works for minutes, and sends that with its requests.
Nobody stores, rotates or leaks an API key.
Anthropic calls this [workload identity federation](https://platform.claude.com/docs/en/manage-claude/workload-identity-federation).

This guide sets it up for a gateway on Kubernetes, in a SPIFFE trust domain or on Google Cloud.

You need:

- the right to administer your organization in the [Claude Console](https://platform.claude.com/),
- a gateway that runs on one of those platforms, with an upstream of the type `anthropic`.

## Choose the identity

The gateway can prove who it is in four ways.
`workloadIdentity.identity` of the upstream names the one you use.

| `identity` | Use it when the gateway | Anthropic sees the subject |
|---|---|---|
| `kubernetes` | runs in a pod | `system:serviceaccount:<namespace>:<service account>` |
| `spiffe` | has a SPIFFE agent beside it, such as SPIRE | its SPIFFE ID, such as `spiffe://example.org/aigw` |
| `google` | runs on Cloud Run, GKE or Compute Engine with a Google service account | the numeric ID of the service account |
| `file:///path` | gets its token from something else that writes a file | whatever that token says |

Prefer the first three over a file.
With them the gateway asks for a new identity token for every sign-in.
A file is replaced on somebody else's schedule, and [that has a cost](#use-a-token-file).

## Tell Anthropic whom to trust

In the Claude Console, open [Workload identity](https://platform.claude.com/keys/workload-identity) and start **Connect workload**.
It creates the three things Anthropic needs.

1. **A service account.** The gateway acts as it. Add it to the workspace whose models the gateway uses.
1. **An issuer.** This is who signs the gateway's identity tokens. What to enter depends on the identity:

   | Identity | Issuer URL | Keys |
   |---|---|---|
   | `kubernetes` | What `kubectl get --raw /.well-known/openid-configuration` shows as `issuer` | Discovery if Anthropic can reach that address from the internet. If not, choose inline keys and paste the `keys` list from `kubectl get --raw /openid/v1/jwks` |
   | `spiffe` | The `jwt_issuer` of your SPIRE server | Discovery if you publish the trust domain's OIDC discovery document, inline keys if not |
   | `google` | `https://accounts.google.com` | Discovery |

   Anthropic never asks for inline keys again.
   When your cluster or your SPIRE server gets a new signing key, paste the new list, or the gateway's sign-in stops with it.

1. **A rule.** It says which tokens of the issuer become which service account. Enter:

   - the subject from the table in [Choose the identity](#choose-the-identity), in full and without a `*`,
   - the audience `https://api.anthropic.com`,
   - the scope `workspace:inference`, which covers the requests the gateway sends and nothing else,
   - one workspace.

   Leave the token lifetime at an hour unless you have a reason.

A rule without an audience, or with a subject like `system:serviceaccount:*`, lets every pod of the cluster use your Anthropic account.

Write down the ID of the organization, the ID of the rule (`fdrl_...`) and the ID of the service account (`svac_...`).

## Configure the upstream

Replace `apiKey` with `workloadIdentity`:

```yaml
upstreams:
  anthropic:
    type: anthropic
    workloadIdentity:
      organization: "00000000-0000-0000-0000-000000000000"
      rule: fdrl_01AbCdEf
      serviceAccount: svac_01AbCdEf
      identity: kubernetes
```

None of these values is a secret.
If the rule covers more than one workspace, also set `workspace` of the upstream to the one the gateway uses.
[`workloadIdentity` in the configuration reference](../../reference/configuration.md#upstreams-name-workloadidentity) lists every key.

Then give the gateway what its identity needs.

### Let a pod ask for its own tokens

With `identity: kubernetes` the gateway asks the cluster for a token of its own service account, for Anthropic and valid for ten minutes, each time it signs in.
The cluster allows that only with a role:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: aigw-identity-token
  namespace: ai-gateway
rules:
  - apiGroups: [""]
    resources: ["serviceaccounts/token"]
    resourceNames: ["aigw"]
    verbs: ["create"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: aigw-identity-token
  namespace: ai-gateway
subjects:
  - kind: ServiceAccount
    name: aigw
    namespace: ai-gateway
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: aigw-identity-token
```

`resourceNames` keeps the gateway from asking for tokens of other service accounts.

The pod also needs its own token mounted, which is the default, and a way to the API server.
If `automountServiceAccountToken` is `false` on the pod or the service account, set it to `true` for the gateway.
If a network policy denies traffic by default, allow the pod to reach the API server.

### Point the gateway at the SPIFFE agent

With `identity: spiffe` the gateway asks the SPIFFE Workload API for a JWT-SVID.
Mount the agent's socket into the gateway and name it in the environment:

```yaml
env:
  - name: SPIFFE_ENDPOINT_SOCKET
    value: unix:///run/spire/agent-sockets/spire-agent.sock
```

The agent needs a registration entry that matches the gateway.
Anthropic wants the claims `iss` and `iat` in the token, and SPIRE only writes `iss` if `jwt_issuer` is set on the server.

### Use a token file

With `identity: file:///path` the gateway reads the file each time it signs in, and whatever writes the file chooses the audience, which has to be `https://api.anthropic.com`.
On Kubernetes, a projected volume writes such a file:

```yaml
volumes:
  - name: anthropic-token
    projected:
      sources:
        - serviceAccountToken:
            audience: https://api.anthropic.com
            expirationSeconds: 600
            path: token
```

Anthropic accepts a token that carries the claim `jti` only once, and the tokens of a current Kubernetes do.
The kubelet replaces the file after about eight of its ten minutes.
So a gateway that restarts in the same pod finds a token it already used, and can't sign in to Anthropic until the kubelet writes the next one.
Requests to this upstream fail for those minutes, or move to the next upstream of the route.
`identity: kubernetes` doesn't have this gap, which is why it is the better choice in a cluster.

## Check that it works

1. Validate the configuration:

   ```bash
   aigw config validate
   ```

1. Start the gateway and read its log. It signs in to every upstream once at the start. A sign-in that fails is the line `upstream has no credential` with the reason, and the gateway keeps running without that upstream's token.
1. Send a request for a model of the upstream:

   ```bash
   curl -sS "$GATEWAY/v1/messages" \
     -H "Authorization: Bearer $(aigw token)" \
     -H "anthropic-version: 2023-06-01" -H "content-type: application/json" \
     -d '{"model":"claude-haiku-5-5","max_tokens":32,"messages":[{"role":"user","content":"Say hello."}]}'
   ```

## If the sign-in fails

Anthropic answers every refused sign-in with the same words, so that nobody can probe a rule.
The reason is in the Claude Console, in the authentication history of workload identity, with the claims Anthropic read from the token.

| The log or the history says | Do this |
|---|---|
| `match_subject_prefix` | Compare the subject of the rule with the one in the history. On Kubernetes it has the namespace and the name of the service account the pod runs as |
| `jti_reused` | The gateway showed a token twice. With a token file, wait for the next file, or move to `kubernetes` or `spiffe` |
| `workspace_id_required` | The rule covers several workspaces. Set `workspace` of the upstream |
| The cluster refused an identity token, with status 403 | Apply the role and the binding from [Let a pod ask for its own tokens](#let-a-pod-ask-for-its-own-tokens), with the name of the gateway's service account |
| The Kubernetes API server can't be reached | Allow the pod to reach the API server in your network policy |
| The gateway doesn't know where the SPIFFE Workload API is | Set `SPIFFE_ENDPOINT_SOCKET`, with `unix://` in front of the path |
| A signature that Anthropic can't check | The issuer's keys changed. Paste the current list into the issuer in the Console |

A request that Anthropic answers with status 403 after a sign-in that worked asks for something the rule's scope doesn't cover.
The gateway's proof of retention is such a request: it reads the workspace through Anthropic's Admin API, which isn't among the endpoints a workload token is documented to reach.
So an upstream that signs in this way may count as one that stores data, and a rule that requires `retention: none` then skips it.
