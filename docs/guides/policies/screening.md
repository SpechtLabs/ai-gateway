---
title: Screen requests and secrets
icon: mdi:key-alert
---

Use this guide to refuse requests by client, version, setup tool, model or header, and to decide what happens to a secret the gateway finds in a prompt.
A request rule is a policy of the kind `GatewayRequest`, and a rule about secrets is one of the kind `SecretFinding`.

## Before you start

- A policy tree, as in [Lay out the policy tree](layout.md). The examples `policies/request/main.sigil` and `policies/secrets/main.sigil` have no rules, only commented ones to start from.
- For rules about secrets to count: `secrets.mode: enforce` in the configuration. With `flag`, the default, every finding is recorded and nothing changes.

## Watch a rule before it refuses anyone

Start every new rule as `flag` and change it to `deny` later.
`flag` lets the request through and records what a `deny` would have said with the request, so you learn how many people a rule concerns before anybody is refused.

## Refuse a client or an old version

1. Add a rule to the request policy.
   The local stack refuses Claude Code before 2.1.300 with this one:

   ```sigil
   policy gateway.request: GatewayRequest@1

   when client.name == "claude-code" and older_than(client.version, "2.1.300") {
     deny(reason: client_too_old, message: "Run `claude update`. This gateway needs Claude Code 2.1.300 or later.")
   }
   ```

2. Write the `message` for the person who reads it in their client.
   Say what to do next.

3. Pick the `reason` from the kind's list: `client_blocked`, `client_too_old`, `setup_too_old`, `not_configured`, `model_not_allowed`, `mcp_not_approved`, `header_blocked` or `not_allowed`.

`older_than` counts a version it can't read as older, so a client that hides its version doesn't get around the rule.

A rule can also name programs, or keep a model from a group:

```sigil
when client.name in ["opencode", "cline"] {
  deny(reason: client_blocked, message: "This client isn't approved. Use Claude Code or Codex.")
}

when "contractors" in user.groups and model.name like "claude-fable-*" {
  deny(reason: model_not_allowed, message: "Contractors can't use Fable. Try claude-sonnet-5-5.")
}
```

Everything under `client` and `setup` is the program's own claim.
A rule about it steers honest users and stops nobody who fakes a header.

## Require your setup tool

A company that hands out its configuration with a tool of its own can ask for that tool and for a version of it.
`setup.tool` and `setup.version` say which tool configured the client:

```sigil
policy gateway.request: GatewayRequest@1

let agent = request.headers["user-agent"]

when agent like "badclient/*" or request.headers has "x-badclient-session-id" {
  deny(reason: client_blocked, message: "This gateway doesn't serve BadClient.")
}

let development = setup.version like "*-dev" or setup.version like "*-dev.*"

when setup.tool == "acme" and not development and older_than(setup.version, "2026.11.0") {
  deny(reason: setup_too_old, message: "Run `acme update`, then start a new session.")
}

when client.name in ["codex", "opencode"] and setup.tool != "acme" {
  flag(reason: not_configured, message: "Run `acme client configure all`.")
}
```

The first rule reads a request header.
A policy sees the headers that can't carry a credential, with their names in lower case.

`aigw setup` names itself the same way, as the tool `aigw` with its own version.
This rule lets builds between releases through and refuses a setup older than 1.2.0:

```sigil
let development = setup.version like "*-dev" or setup.version like "*-dev.*"

when setup.tool == "aigw" and not development and older_than(setup.version, "1.2.0") {
  deny(reason: setup_too_old, message: "Update aigw, run `aigw setup`, then start a new session.")
}
```

[What setup writes](../../reference/client-setup.md#the-version-of-the-setup) says how a client carries the version.

The release tag may carry a suffix.
`acme-2026.10.0-dev` has the version `2026.10.0-dev`, which the rule above exempts, and `acme-2026.11.0+4f2a91c` has a build label that `older_than` ignores.
Without the exemption a `-dev` version counts as older than the release of the same number.

## Decide what happens to a secret

The gateway searches every prompt, and the arguments of every MCP tool call, for secrets.
Without a rule a finding is flagged: the request goes through unchanged and the finding is recorded.

1. Look at the findings first, with `secrets.mode: flag`.

2. Set `secrets.mode: enforce` and add rules to the secrets policy:

   ```sigil
   policy gateway.secrets: SecretFinding@1

   when finding.detector in ["private-key", "gcp-service-account"] {
     block(reason: high_risk, message: "Your prompt contains a private key. Remove it and rotate the key.")
   }

   when finding.detector in ["aws-key", "aws-secret-key", "github-token"] {
     redact(reason: secret_found)
   }

   when finding.fingerprint == "0123456789abcdef" {
     allow(reason: known_safe)
   }
   ```

`block` refuses the request, and `redact` sends a placeholder in place of the secret.
`allow` with the fingerprint of one value lets a secret through that is known to be harmless.
The policy never sees the secret itself.

Redaction can damage files: an agent reads a file, sees a placeholder and writes that back.

## Test the rules

Add a case for each rule to the `main_test.yaml` next to the policy.
A kind with one decision expects `decision` and `reason` directly:

```yaml
roots: GatewayRequest
cases:
  - name: an old Claude Code is refused
    input:
      user: { id: "entra:eva" }
      client: { name: claude-code, version: "2.1.100" }
    expect: { decision: deny, reason: client_too_old }
  - name: a current one goes ahead
    input:
      user: { id: "entra:eva" }
      client: { name: claude-code, version: "2.1.300" }
    expect: { decision: allow, reason: no_rule_matched }
```

```yaml
roots: SecretFinding
cases:
  - name: a private key blocks the request
    input:
      user: { id: "entra:eva" }
      finding: { detector: private-key }
    expect: { decision: block, reason: high_risk }
  - name: another kind of secret is flagged
    input:
      user: { id: "entra:eva" }
      finding: { detector: slack-token }
    expect: { decision: flag, reason: secret_found }
```

## Check that it worked

1. Check and test the tree:

   ```bash
   aigw policy check policies
   aigw policy test policies
   ```

2. After the tree is published, send a request the rule should refuse.
   On [the local stack](../develop/local-stack.md), whose policies hold the rule above, an old Claude Code gets status 403:

   ```console
   $ TOKEN=$(curl -s 'localhost:9000/token?user=eva&groups=engineering')
   $ curl -s localhost:8080/v1/messages -H "Authorization: Bearer $TOKEN" \
       -H 'User-Agent: claude-cli/2.1.100 (external, cli)' \
       -d '{"model":"claude-sonnet-5-5","max_tokens":50,"messages":[{"role":"user","content":"Hi"}]}'
   {"type":"error","error":{"type":"permission_error","message":"Run `claude update`. This gateway needs Claude Code 2.1.300 or later. The rule's reason is \"client_too_old\".","aigw_code":"policy_denied"},"request_id":"01a2b74a-63f1-7a7c-90bb-35cbd1bb9107"}
   ```

   A prompt with a private key gets status 403 with the code `secret_in_prompt`, and the message of the rule.

3. List what was refused:

   ```bash
   aigw usage refusals
   ```

   Each line names the request, the person, the error code and the reason.
   `aigw usage explain <request ID>` says more about one of them.

## Without a counterpart

A guardrail that refuses virtual keys has no counterpart, because the gateway has none.

## Related

- [GatewayRequest](../../reference/policies/gateway-request.md) and [SecretFinding](../../reference/policies/secret-finding.md) list the inputs, the decisions and the order of the reasons.
- [`secrets`](../../reference/configuration.md#secrets-telemetry-and-policies) lists the modes and how to switch a detector off.
- [Decide who may use a server and its tools](../mcp/rules.md) covers the rules for MCP tools, and [See what was called and stop it](../mcp/audit.md#find-servers-that-go-around-the-gateway) the request rule about MCP servers that go around the gateway.
- [Error codes](../../reference/errors.md) lists what a refused person reads.
