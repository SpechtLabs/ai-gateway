---
title: Grant models and MCP servers
icon: mdi:account-key
---

Use this guide to give a group of people, a single person or a pipeline models or MCP servers.
Nobody gets anything without a rule of the kind `GatewayAccess`.

## Before you start

- A policy tree, as in [Lay out the policy tree](layout.md).
- The models under `models` and the MCP servers under `mcp.servers` in the configuration. A rule names them, or a pattern over their names.
- The name of the group as the gateway knows it. A group name in a rule is a role of the token or a SCIM group, by its display name or its object ID.

## Give a group models

1. Open the access policy.
   This is `policies/access/main.sigil` of the example tree without its comments:

   ```sigil
   policy gateway.access: GatewayAccess@1

   let restricted = ["claude-fable-*", "gpt-daybreak-*"]

   when "ci" not in user.groups {
     models(reason: everyone, names: ["*"], except: restricted)
     servers(reason: everyone, names: ["docs", "github"])
   }

   when "engineering" in user.groups {
     models(reason: engineering_builds_with_it, names: ["claude-fable-*"])
   }

   when "security" in user.groups {
     models(reason: security_research, names: ["gpt-daybreak-*"])
   }

   when user.id == "github-actions:example-org/code-review" {
     models(reason: review_pipeline, names: ["claude-sonnet-*"])
   }

   when user.id == "github-actions:example-org/release-notes" {
     models(reason: release_notes_pipeline, names: ["claude-haiku-*"])
   }
   ```

2. Add a rule for the group:

   ```sigil
   when "research" in user.groups {
     models(reason: research_evaluates_it, names: ["claude-fable-*"])
   }
   ```

`names` takes names of models and patterns such as `claude-sonnet-*`, where `*` stands for any run of characters.
A list that several rules use gets a name with `let`, as `restricted` does.

Every rule that applies adds what it grants, so somebody in `engineering` and `security` has every model.
A pipeline that signs in with the group `ci` matches none of the first three rules, and only the two pipelines named by their ID get a model.

## Keep a model out of a broad grant

`except` leaves names out of one grant.
The first rule of the example gives `*` to everyone and leaves out Fable and Daybreak, so a new model is open to everyone the day it is in the configuration, and these two never are.

`except` holds for the rule it is written in and for no other.
What one rule leaves out, another rule can grant, which is how `engineering` gets Fable.
A model that nobody may get by accident has to be in the `except` of every rule with a broad pattern.

## Give a group MCP servers

The decision `servers` of the same policy gives MCP servers, by their keys under `mcp.servers` or by a pattern over them:

```sigil
when "sre" in user.groups {
  servers(reason: on_call, names: ["deploy"])
}
```

`except` works as it does for models.
A server that no rule grants is open to nobody.
A person who may not use a server gets the same answer as for a server that doesn't exist.

## Name a single person or pipeline

Compare `user.id` with the whole ID, which never changes:

```sigil
when user.id == "github-actions:example-org/code-review" {
  models(reason: review_pipeline, names: ["claude-sonnet-*"])
}
```

The ID starts with the name of the issuer, such as `entra:<object ID>`.
With several issuers in `auth.issuers`, a rule that compares `user.name` is for whoever has this name at any of them, so use `user.id` in rules that matter.

## Test the rule

Add a case to the `main_test.yaml` next to the policy, one for the new rule and one for somebody no rule applies to:

```yaml
roots: GatewayAccess
cases:
  - name: research gets Fable
    input:
      user: { id: "entra:rita", groups: [research] }
    expect:
      outcome_in_order:
        - decision: models
          reason: everyone
          payload: { names: ["*"], except: ["claude-fable-*", "gpt-daybreak-*"] }
        - decision: models
          reason: research_evaluates_it
          payload: { names: ["claude-fable-*"] }
        - decision: servers
          reason: everyone
          payload: { names: [docs, github] }
  - name: a pipeline without a rule of its own gets nothing
    input:
      user: { id: "github-actions:example-org/other", groups: [ci] }
    expect:
      outcome_in_order: []
```

## Check that it worked

1. Check and test the tree:

   ```bash
   aigw policy check policies
   aigw policy test policies
   ```

2. Validate the configuration against the rules:

   ```bash
   aigw config validate --config aigw.yaml --group research
   ```

   A name or pattern that fits no model or MCP server of the configuration is a warning, and a malformed pattern is an error.
   A group that nobody has gives nobody anything, so a misspelled name fails closed.
   `--group` names a group to ask the rules for when neither the file nor a rule mentions it.

3. Ask the policy what one person gets:

   ```console
   $ echo '{"user": {"id": "entra:eva", "groups": ["engineering"]}}' | aigw policy eval --policy gateway.access policies
   gateway.access: 3 decisions
     models(reason: everyone)                    policies/access/main.sigil:20:3 (gateway.access)
       names = ["*"]
       except = ["claude-fable-*", "gpt-daybreak-*"]
     models(reason: engineering_builds_with_it)  policies/access/main.sigil:25:3 (gateway.access)
       names = ["claude-fable-*"]
       except = []
     servers(reason: everyone)                   policies/access/main.sigil:21:3 (gateway.access)
       names = ["docs", "github"]
       except = []
   ```

   The command prints a trace below these lines, with the condition that held for each decision.

## Related

- [GatewayAccess](../../reference/policies/gateway-access.md) lists the inputs and the two decisions.
- [Users and groups](../../understanding/users-and-groups.md) explains where the groups of a person come from.
- [Decide who may use a server and its tools](../mcp/rules.md) continues with rules for single tools.
