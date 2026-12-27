---
title: Decide who may use a server and its tools
icon: mdi:gavel
---

Use this guide to limit a server to groups of people, to write rules for single tools and their arguments, and to limit how often tools are called.

## Before you start

- A server under `mcp.servers` with approved tools, as in [Approve a server's tools](approve-tools.md).
- A policy tree, as in [Lay out the policy tree](../policies/layout.md).

## Limit a server to groups

Without `mcp.groups`, everyone who can sign in may use every server.

1. Group the servers in the configuration, as models are grouped:

   ```yaml
   mcp:
     groups:
       common: [docs, "git*"]
       production: [deploy]
     restrictedGroups: [production]
   ```

   A group is a list of patterns over the keys of the servers.
   A group under `restrictedGroups` is left out of wider groups, so a pattern such as `*` in `common` doesn't hand out `deploy`, and only a rule that names `production` does.

2. Give the groups to people in the access policy:

   ```sigil
   policy gateway.access: GatewayAccess@1

   when "ci" not in user.groups {
     servers(reason: everyone, groups: ["common"])
   }

   when "sre" in user.groups {
     servers(reason: on_call, groups: ["production"])
   }
   ```

Every rule that applies adds its groups, and a person without a rule gets no server.
A person who may not use a server gets the same answer as for a server that doesn't exist.
[Grant models and MCP servers](../policies/access.md#give-a-group-mcp-servers) has the rest.

For a server with `auth: exchange`, a rule can also name another audience for the token of some people.
[Give a group another token audience](sign-in.md#give-a-group-another-token-audience) shows it.

## Write a rule for a tool

Groups decide who may use a server.
A policy of the kind `GatewayTool` decides about every single tool of it: who sees it, who may call it, and with which arguments.
In the example tree it is `policies/tool/main.sigil`, which allows every tool and flags the calls of tools that are marked as destructive.

The policy is evaluated for every tool of a list, and again for every call.
A tool that a rule denies for a list is left out of it, so a person doesn't see what they can't call.
A denied call is answered with the rule's `message`, which the person and the model both read.

1. Keep a kind of tool from a group.
   This rule keeps tools that delete or overwrite away from contractors, in lists and in calls, and the second one records every write to Jira without refusing it:

   ```sigil
   policy gateway.tool: GatewayTool@1

   let contractor = "contractors" in user.groups

   when contractor and tool.destructive {
     deny(reason: tool_not_allowed, message: "Contractors can't run tools that delete or overwrite.")
   }

   when server.name == "jira" and not tool.read_only and not call.listing {
     flag(reason: write_access, message: "A write to Jira.")
   }
   ```

2. Or look at an argument.
   A list has no arguments, so the tool stays visible and only the call to `main` is refused:

   ```sigil
   policy gateway.tool: GatewayTool@1

   when server.name == "github" and tool.name == "merge_pull_request" and call.arguments["base"] == "main" {
     deny(reason: argument_not_allowed, message: "Merging to main goes through the merge queue.")
   }
   ```

3. Start with `flag` in place of `deny`.
   `flag` lets the call through and records what a `deny` would have said.

4. Pick the `reason` from the kind's list.
   When several rules match, a `deny` wins over a `flag`, and among the same decision the reason that comes first in this list wins: `client_too_old`, `server_not_allowed`, `tool_not_allowed`, `argument_not_allowed`, `destructive`, `write_access`, `open_world`, `not_allowed`.

Without a matching rule a tool is allowed.

### Know what a rule sees

[GatewayTool](../../reference/policies/gateway-tool.md#inputs) lists every input.
Four points matter when you write a rule:

- `tool.read_only`, `tool.destructive`, `tool.idempotent` and `tool.open_world` come from the annotations the server gave the tool when it was approved. They are the server's own claims: a rule that relies on `tool.read_only` trusts the server to tell the truth, and an approval is the moment to check it.
- A tool without annotations counts as the protocol has it: it may change things, delete, and reach beyond its server. `destructive` and `open_world` are `true` unless the server says otherwise or says that the tool only reads.
- For a server with `tools: open`, a list isn't filtered, and a call is judged as that of a tool without annotations.
- Everything under `client` is the program's own claim.

`call.arguments` holds the top-level arguments of a call as text.
Strings are there as they are, and numbers and booleans as text, such as `"7"` and `"true"`.
Objects, lists and nulls are left out, and a value longer than 4096 bytes is cut off there.
An argument that is missing reads as `""`, and `call.arguments has "base"` tells a missing one from an empty one.

::: warning A rule with `!=` hides the tool
A rule that compares an argument with `!=` matches every list as well, because the argument reads as `""` there.
Add `and not call.listing` to such a rule, or the tool disappears for everyone.
:::

### Secrets in arguments

The arguments of every call are also searched for secrets, as prompts are, because they are on their way to a third party.
With `secrets.mode: enforce` the policy for secrets decides: `block` refuses the call, and `redact` sends the server a placeholder in place of the secret.
[Screen requests and secrets](../policies/screening.md#decide-what-happens-to-a-secret) shows that policy.

## Limit how often tools are called

A model in a loop calls a tool as fast as the server answers.
Behind a shared credential the server sees all of that as one caller, and its own limit then hits everybody.

Set a limit for every server, and another one where a server needs it:

```yaml
mcp:
  callsPerMinute: 120
  servers:
    search:
      url: https://search.example.com/mcp
      callsPerMinute: 20
    docs:
      url: https://docs-mcp.example.com/mcp
      callsPerMinute: 0
```

The limit is per person and server, counted in Redis across all replicas, in minutes of the clock.
`mcp.callsPerMinute` is for every server that doesn't say, a server's own number replaces it, and 0 means no limit.
Without either, nothing is limited.

A call over the limit doesn't reach the server.
The model gets a tool result that says so and how many seconds to wait, with HTTP 200, so the client keeps the server and the model can do something else in the meantime.
The call is in [the record of calls](audit.md#see-what-was-called) as denied, with the reason `rate_limited`.

Lists, resources and prompts don't count, only calls of tools.
A call a rule refuses counts, because the limit is asked first.

If Redis is away, calls aren't counted and go through.
A limit protects a server from too many calls, and losing it for a while is better than losing every tool.

## Test the rules

Write a case for each rule in a `main_test.yaml` next to the policy:

```yaml
roots: GatewayTool
cases:
  - name: a merge to main is refused
    input:
      user: { id: "entra:eva" }
      server: { name: github }
      tool: { name: merge_pull_request }
      call: { arguments: { base: main } }
    expect: { decision: deny, reason: argument_not_allowed }
  - name: the tool stays in the list
    input:
      user: { id: "entra:eva" }
      server: { name: github }
      tool: { name: merge_pull_request }
      call: { listing: true }
    expect: { decision: allow, reason: no_rule_matched }
```

## Check that it worked

1. Check and test the tree, and validate the configuration against it:

   ```bash
   aigw policy check policies
   aigw policy test policies
   aigw config validate --config aigw.yaml
   ```

   A rule that names a group of MCP servers the configuration lacks is an error.

2. See which conditions led to a decision:

   ```bash
   aigw policy eval --policy gateway.tool --input call.json policies
   ```

   The input is a JSON object with the inputs of the kind, such as `{"server": {"name": "github"}, "tool": {"name": "merge_pull_request"}, "call": {"arguments": {"base": "main"}}}`.

3. After the tree is published, look at what the rule did to real calls:

   ```bash
   aigw mcp calls github --decision denied --since 7d
   ```

   The last column names the rule with its file, its line and its reason.

The policies reload while the gateway runs, within about a minute.
The groups and the limits are configuration and take effect with a new revision.

## Related

- [GatewayTool](../../reference/policies/gateway-tool.md) lists the inputs, the decisions and the order of the reasons. The file `policies/kinds/gateway_tool.sigil` has the same for your editor.
- [GatewayAccess](../../reference/policies/gateway-access.md) defines the decision `servers`.
- [How the MCP gateway works](../../understanding/mcp-gateway.md#rules-for-tools) explains when the rules are asked.
- [See what was called and stop it](audit.md) covers the record of calls and the switches.
