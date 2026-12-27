---
title: Check, test and explain rules
icon: mdi:test-tube
---

Use this guide before a change to the policies reaches a gateway, and when you want to know why a policy decided what it did.
`aigw policy` is the Sigil command line with the gateway's kinds and functions built in, so a policy behaves there as it does in the server.

## Before you start

- The policy tree on your disk, as in [Lay out the policy tree](layout.md).
- The `aigw` binary. None of the commands here needs a running gateway, except `aigw usage explain`.

## Check a change

`aigw policy check` parses and type-checks the whole tree and compiles it as the gateway does.

```console
$ aigw policy check policies
✓ checked 16 files, no problems found
```

A mistake is named with the file, the line and the fix, and the command exits with 1:

```console
$ aigw policy check policies
policies/access/main.sigil:25:46 (gateway.access): error: decision models has no payload field "name"
   |
25 |   models(reason: engineering_builds_with_it, name: fable)
   |                                              ^^^^
   = help: did you mean "names"? models takes reason: any, names: list<string>, and except: list<string> = []
```

`check` looks at the rules alone.
`aigw config validate --config aigw.yaml` asks them about the models, MCP servers and budgets of a configuration, and reports a rule that names something the configuration doesn't have.

## Write test cases

A file named `*_test.yaml` next to a policy holds cases: an input, and what the policy has to return for it.

1. Name the kind with `roots`.
   The cases then run against every policy of that kind together, as the gateway loads them, and still hold after you split a policy into several files.

2. For a kind that collects every rule that applies, list the whole outcome under `outcome_in_order`.
   These two cases are from `policies/access/main_test.yaml`:

   ```yaml
   roots: GatewayAccess
   cases:
     - name: engineering also gets Fable
       input:
         user: { id: "entra:eva", groups: [engineering] }
       expect:
         outcome_in_order:
           - decision: models
             reason: everyone
             payload: { names: ["*"], except: ["claude-fable-*", "gpt-daybreak-*"] }
           - decision: models
             reason: engineering_builds_with_it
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

   The entries come in the order the evaluation returns them: by decision, in the order the kind declares them, and then by the place of the rule in the file.
   `payload` compares the fields it lists.

3. For a kind with one decision, such as `GatewayServerRoute` or `GatewayRequest`, expect `decision` and `reason` directly:

   ```yaml
   roots: GatewayServerRoute
   cases:
     - name: without a rule the configured sign-in of the server applies
       input:
         user: { id: "entra:eva", groups: [sre] }
         server: { name: deploy, auth: user }
       expect: { decision: configured, reason: no_rule_matched }
   ```

4. Write a case for every rule, and one for somebody no rule applies to.

[Policies](../../reference/policies/index.md#the-kinds) says which kinds collect and which have one decision.

## Run the tests

```console
$ aigw policy test policies
ok    policies/access/main_test.yaml  7 cases
ok    policies/budget/main_test.yaml  5 cases
ok    policies/models/main_test.yaml  14 cases
ok    policies/request/main_test.yaml  2 cases
ok    policies/secrets/main_test.yaml  1 case
ok    policies/server/main_test.yaml  1 case
ok    policies/tool/main_test.yaml  3 cases
ok    policies/translation/main_test.yaml  13 cases
✓ 46 cases passed in 8 files
```

A failing case prints what it wanted and what it got, and the command exits with 1, so a pipeline stops on it:

```console
$ aigw policy test policies
ok    policies/access/main_test.yaml  7 cases
--- FAIL: policies/budget/main_test.yaml:8: engineering gets a higher weekly limit
      want position 1, limit(reason: engineering_plan) at policies/budget/main.sigil:10:3 (gateway.budget): dollars = 600
      got  position 1, limit(reason: engineering_plan) at policies/budget/main.sigil:10:3 (gateway.budget): dollars = 400
FAIL  policies/budget/main_test.yaml  1 of 5 cases failed
...
✗ 1 of 46 test cases failed in 8 files
```

`--run <expression>` picks cases by name, and `-v` lists the passing ones too.

Run `check` and `test` in the pull request that changes a policy, before the tree reaches a gateway.

## Explain a decision

`aigw policy eval` evaluates one policy against an input and prints every decision with the rule and the condition that led to it.
The input is a JSON or YAML object with the inputs of the kind, on stdin or in a file named with `--input`.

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

trace: 3 candidates
  * models(reason: everyone)                    policies/access/main.sigil:20:3 (gateway.access)
      when "ci" not in user.groups
      names = ["*"]
      except = ["claude-fable-*", "gpt-daybreak-*"]
  * models(reason: engineering_builds_with_it)  policies/access/main.sigil:25:3 (gateway.access)
      when "engineering" in user.groups
      names = ["claude-fable-*"]
      except = []
  * servers(reason: everyone)                   policies/access/main.sigil:21:3 (gateway.access)
      when "ci" not in user.groups
      names = ["docs", "github"]
      except = []
```

For a model, the trace names the arm of the `match` block that won:

```console
$ echo '{"user": {"id": "entra:eva"}, "model": {"name": "claude-fable-5-2"}}' | aigw policy eval --policy gateway.models policies
gateway.models: 1 decision
  route(reason: must_not_be_stored)  policies/models/main.sigil:21:28 (gateway.models)
    via = [{"until": none, "upstream": "bedrock-zdr"}]
    retention = none

trace: 1 candidate
  * route(reason: must_not_be_stored)  policies/models/main.sigil:21:28 (gateway.models)
      when match model.name { like "claude-fable-*" }
      via = [{"until": none, "upstream": "bedrock-zdr"}]
      retention = none
```

`eval` asks the policy once, so for a name that a `serve` answers it prints the `serve`, and you ask again with the new name.
Once you have split a kind over several files, `--roots GatewayModel` in place of `--policy` evaluates all of them together, as the gateway does.

## List what a policy can decide

`aigw policy explain` lists every decision a policy can make, each with its conditions, without an input:

```console
$ aigw policy explain --policy gateway.budget policies
gateway.budget: 5 rules from 1 policy

  limit(reason: engineering_plan)                     gateway.budget:10
    when "engineering" in user.groups
    with budget = "weekly"
    with dollars = 600
...
```

## Explain a request that already ran

`aigw usage explain <request ID>` shows what the gateway decided about one request: how the name became a model, what let the person use it, which rule routed it, and every upstream of the route with the reason it was called or left out.
The lines about the name and about access name the rule that decided, with its file, its line and its reason.
The request ID is in the `X-Aigw-Request-Id` header of every answer and in the web UI.

## Related

- [Commands](../../reference/commands.md#work-with-policies) lists the flags of every `aigw policy` command.
- [Trace codes](../../reference/trace-codes.md) lists the codes `aigw usage explain` prints.
- [See what a change does before it ships](../configure/preview-a-change.md) compares two versions of the tree for groups of people.
