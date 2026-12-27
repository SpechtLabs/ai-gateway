---
title: Publish a short name or retire a model
icon: mdi:tag-outline
---

Use this guide to answer a name with another model: a short name for a long one, a name that moves with every release, or the name of a model you retire.
The decision is `serve`, in the same `match` block that routes the models.

## Before you start

- A model policy that routes the model that answers, as in [Route a model with failover and a quota share](routing.md).
- The model that answers under `models` in the configuration.

## Publish a short name

1. Add a `serve` arm above the `route` arms of the block, since the first arm that fits wins:

   ```sigil
   "claude-opus-5" => serve(reason: short_name, as: "claude-opus-5-5")
   "deepseek-v4.1-flash" => serve(reason: short_name, as: "deepseek-v4.1-flash-1017")
   ```

2. Keep the arm that routes the model that answers.
   A request for `claude-opus-5` is asked again as `claude-opus-5-5`, which fits `claude-*` and takes that route.

The answer carries the name the client sent, and the trace and the usage event carry both.

## Retire a model

A retired model is the same statement with another reason:

```sigil
"claude-opus-4-5" => serve(reason: retired, as: "claude-opus-latest")
```

## Let one team try the next version

An arm can depend on the person, with `if` after the pattern.
This block publishes a name that moves and gives the group `platform` the next version under it:

```sigil
policy gateway.models: GatewayModel@1

match model.name {
  "claude-opus-latest" if "platform" in user.groups => serve(reason: preview_for_platform, as: "claude-opus-5-7")
  "claude-opus-latest" => serve(reason: current_release, as: "claude-opus-5-5")
  "claude-opus-4-5" => serve(reason: retired, as: "claude-opus-latest")

  like "claude-*" => route(reason: bedrock_first, via: [Step(upstream: "bedrock"), Step(upstream: "foundry-claude")])
}
```

Here `claude-opus-4-5` becomes `claude-opus-latest`, then `claude-opus-5-5`, then the route.

## Know what a name can do

Four rules bound a name:

- A chain has at most four names, the one the client sent included. A request whose chain is longer, or comes back to a name, is refused.
- Access, price and budget are those of the model that answers. A name that stands for a model a person may not use is refused for that person.
- A session keeps the model it started with. A changed rule applies to the next session, because a prompt cache and encrypted reasoning belong to one model.
- The `serve` arms stand above the `route` arms of the same block, since the first arm that fits wins.

## Test the name

Add a case for each name to the `main_test.yaml` next to the policy:

```yaml
roots: GatewayModel
cases:
  - name: the platform team gets the preview under the moving name
    input:
      user: { id: "entra:paul", groups: [platform] }
      model: { name: claude-opus-latest }
    expect:
      outcome_in_order:
        - decision: serve
          reason: preview_for_platform
          payload: { as: claude-opus-5-7 }
  - name: everyone else gets the current release
    input:
      user: { id: "entra:eva" }
      model: { name: claude-opus-latest }
    expect:
      outcome_in_order:
        - decision: serve
          reason: current_release
          payload: { as: claude-opus-5-5 }
```

## Check that it worked

1. Check and test the tree:

   ```bash
   aigw policy check policies
   aigw policy test policies
   ```

2. Validate the configuration against the rules:

   ```bash
   aigw config validate --config aigw.yaml
   ```

   It reports a `serve` that ends in a name `models` doesn't have, a loop and a chain of more than four names as errors.
   It follows every name it can start from: the names under `models` and the names their chains pass through.
   A loop among names that no `models` entry leads to is not found, and is refused at request time.

3. Ask the policy about the name:

   ```console
   $ echo '{"user": {"id": "entra:eva"}, "model": {"name": "claude-opus-5"}}' | aigw policy eval --policy gateway.models policies
   gateway.models: 1 decision
     serve(reason: short_name)  policies/models/main.sigil:18:22 (gateway.models)
       as = "claude-opus-5-5"
   ```

   `eval` asks the policy once, so for a name that a `serve` answers it prints the `serve`.
   Ask again with the new name to see the route.

4. After the tree is published, send a request with the name and run `aigw usage explain <request ID>`.
   Its first lines say how the name became a model.

## Related

- [GatewayModel](../../reference/policies/gateway-model.md#chains-of-names) defines chains of names.
- [Trace codes](../../reference/trace-codes.md) lists what a trace says about a name.
