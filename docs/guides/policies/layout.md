---
title: Lay out the policy tree
icon: mdi:file-tree-outline
---

Use this guide to start a policy tree for your gateway, to split a policy into several files, or to share a list between files.

## Before you start

- A configuration file for the gateway.
- A checkout of the ai-gateway repository, for its `policies` directory with one example per kind.

## Start from the example tree

1. Copy the repository's `policies` directory next to your configuration.

   ```text
   policies/
     access/main.sigil        who gets which models and MCP servers
     models/main.sigil        where a model runs
     translation/main.sigil   which formats reach an upstream
     budget/main.sigil        the limits of people
     server/main.sigil        which token audience an MCP server gets
     request/main.sigil       whether a request goes ahead
     secrets/main.sigil       what happens to a secret in a prompt
     tool/main.sigil          which tools of MCP servers people see and call
     kinds/                   the kinds as files, for your editor
   ```

   Each example has a `main_test.yaml` next to it, with a case for every rule.

2. Point the setting `policies` at the directory:

   ```yaml
   policies: ./policies
   ```

   A gateway without the key `policies` starts, and answers every request for a model with a 403.

3. Replace the names in the examples with yours: the models, the MCP servers, the upstreams, the budgets and the groups of people.
   The other guides of this section take one policy each.

## Write a rule

A rule has a condition and one or more decisions, and every decision names a reason:

```sigil
when "engineering" in user.groups {
  models(reason: engineering_builds_with_it, names: ["claude-fable-*"])
}
```

For the five kinds about access, models, translation, MCP sign-in and budgets, the reason is a name you choose.
Pick one that says why the rule exists, because the trace of a request shows it next to the decision.
The kinds `GatewayRequest`, `SecretFinding` and `GatewayTool` have fixed lists of reasons, which [their reference pages](../../reference/policies/index.md#reasons) list.

## Split a policy into several files

The layout is yours to change.
The header of a file says which kind it is for, and every policy of a kind counts.

1. Give each file a policy name of its own and the same kind:

   ```sigil
   policy gateway.models.claude: GatewayModel@1

   match model.name {
     like "claude-*" => route(reason: bedrock_first, via: [Step(upstream: "bedrock"), Step(upstream: "foundry-claude")])
   }
   ```

   ```sigil
   policy gateway.models.gpt: GatewayModel@1

   match model.name {
     like "gpt-*" => route(reason: only_on_bedrock, via: [Step(upstream: "bedrock")])
   }
   ```

2. Give each file models the other doesn't match.
   Two files that route the same model in different ways are an error, and the request is refused with a message that names both rules.

3. Write the test files with `roots: GatewayModel` in place of a policy name.
   The cases then run against every policy of the kind together, as the gateway loads them, and still hold after the split.

A file per provider, or a file a team owns, works the same way for every kind.
Order counts inside one `match` block and nowhere else: two `when` rules, or two files, never depend on their order.

## Share names between files

A list that several policies need goes into a module, a file without a kind.

1. Write the module and mark what it shares with `pub`:

   ```sigil
   module names

   pub let eu = ["bedrock-eu", "foundry-eu"]
   ```

2. Bring the name into a policy of any kind with `use`:

   ```sigil
   policy gateway.models: GatewayModel@1

   use names.{eu}

   match model.name {
     like "claude-*" if "eu-only" in user.groups => route(reason: eu_contract, via: collect u in eu: Step(upstream: u))
     like "claude-*" => route(reason: bedrock_first, via: [Step(upstream: "bedrock"), Step(upstream: "foundry-claude")])
   }
   ```

   `collect` builds a list from a list, here a step for every upstream of the module.

A list that one file uses several times gets a name with `let` in that file.

## Check that it worked

```console
$ aigw policy check policies
✓ checked 16 files, no problems found
```

The count includes the kind files and the modules.
Then validate the configuration, which asks the rules about every model, MCP server and budget it lists:

```bash
aigw config validate --config aigw.yaml
```

## Related

- [Rules and inventory](../../understanding/policies.md) explains why the rules are policies and the inventory is YAML.
- [Policies](../../reference/policies/index.md) describes the tree, the eight kinds and what each decides without a rule.
- [Check, test and explain rules](test.md) covers the commands in full.
