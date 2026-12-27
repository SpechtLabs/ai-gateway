---
title: Route a model with failover and a quota share
icon: mdi:routes
---

Use this guide to say where a model runs, in which order its upstreams are tried, and how much of an upstream's quota new sessions may fill.
A model that no rule of the kind `GatewayModel` routes runs nowhere.

## Before you start

- A policy tree, as in [Lay out the policy tree](layout.md).
- Every upstream you want to name under `upstreams` in the configuration, with the model in its list. [Add providers and models](../configure/providers-and-models.md) shows how.

## Route a model family

1. Open the model policy.
   `policies/models/main.sigil` of the example tree holds one `match` block over the name of the model:

   ```sigil
   policy gateway.models: GatewayModel@1

   let bedrock = [Step(upstream: "bedrock")]

   match model.name {
     "claude-opus-5" => serve(reason: short_name, as: "claude-opus-5-5")
     "deepseek-v4.1-flash" => serve(reason: short_name, as: "deepseek-v4.1-flash-1017")

     like "claude-fable-*" => route(reason: must_not_be_stored, via: [Step(upstream: "bedrock-zdr")], retention: none)
     like "claude-*" => route(reason: bedrock_first, via: [Step(upstream: "bedrock"), Step(upstream: "foundry-claude")])

     // Azure takes what Bedrock's quota can't: new sessions start on Bedrock
     // until 80 percent of its quota is used.
     "gpt-6.1-sol" => route(reason: fill_bedrock_quota, via: [Step(upstream: "bedrock", until: 80), Step(upstream: "foundry-gpt")])
     "gpt-5.6-luna" => route(reason: only_on_azure, via: [Step(upstream: "foundry-gpt")])
     like "gpt-*" => route(reason: only_on_bedrock, via: bedrock)

     in ["ergo-1.0", "kimi-k3", "glm-5.3", "minimax-m2.5"] => route(reason: only_on_bedrock, via: bedrock)
     like "grok-*" => route(reason: oracle_first, via: [Step(upstream: "oracle"), Step(upstream: "foundry-models")])
     like "deepseek-*" => route(reason: only_on_azure, via: [Step(upstream: "foundry-models")])
     "kimi-k3.1-pro" => route(reason: only_on_azure, via: [Step(upstream: "foundry-models")])
     "qwen3.8-27b" => route(reason: own_cluster, via: [Step(upstream: "oracle-dedicated")])
     "decision-1" => route(reason: own_deployment, via: [Step(upstream: "foundry-decision")])
   }
   ```

2. Add an arm for your model, or change the one that fits it.
   An arm matches one name, a list of names with `in`, or a pattern with `like`.

3. Put a specific arm above a general one.
   The first arm that fits wins, as in a switch: `claude-fable-5-2` fits `claude-fable-*` and `claude-*`, and takes the first.

A list that several arms use gets a name with `let`, as `bedrock` does.

## Add a second upstream for failover

List the upstreams under `via` in the order of failover.
For Claude that is Bedrock first and Azure second:

```sigil
like "claude-*" => route(reason: bedrock_first, via: [Step(upstream: "bedrock"), Step(upstream: "foundry-claude")])
```

A session stays on the upstream it started on while that one is healthy.
[How failover keeps a session alive](../../understanding/failover.md) explains when it moves and what moving costs.

## Give an upstream a share of its quota

1. Let the gateway know how full the upstream is.
   Set `quota: { source: auto }` on the upstream in the configuration:

   ```yaml
   upstreams:
     bedrock:
       type: bedrock
       region: us-east-1
       quota: { source: auto }
   ```

2. Set `until` on the step.
   New sessions for `gpt-6.1-sol` start on Bedrock until 80 percent of its quota is used, and on Azure after that:

   ```sigil
   "gpt-6.1-sol" => route(reason: fill_bedrock_quota, via: [Step(upstream: "bedrock", until: 80), Step(upstream: "foundry-gpt")])
   ```

A step without `until` uses the upstream's own `newSessionsUntil`, which is 80% unless the configuration says otherwise.
[Filling a quota without hitting it](../../understanding/failover.md#filling-a-quota-without-hitting-it) explains the reasoning.

## Test the route

Add a case to `policies/models/main_test.yaml`:

```yaml
roots: GatewayModel
cases:
  - name: Sol fills the quota of Bedrock before Azure
    input:
      user: { id: "entra:eva", groups: [engineering] }
      model: { name: gpt-6.1-sol, requested: gpt-6.1-sol }
    expect:
      outcome_in_order:
        - decision: route
          reason: fill_bedrock_quota
          payload:
            via: [{ upstream: bedrock, until: 80 }, { upstream: foundry-gpt }]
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

   Every upstream a step names has to exist under `upstreams` and has to list the model.
   A route to an upstream the configuration lacks is an error:

   ```text
   error    The rule at models.sigil:4 routes "claude-sonnet-5-5" to the upstream "anthropc", which is not in `upstreams`.
   ```

   A model of the configuration that no rule routes is a warning.

3. Ask the policy about one model:

   ```console
   $ echo '{"user": {"id": "entra:eva"}, "model": {"name": "gpt-6.1-sol"}}' | aigw policy eval --policy gateway.models policies
   gateway.models: 1 decision
     route(reason: fill_bedrock_quota)  policies/models/main.sigil:26:20 (gateway.models)
       via = [{"until": 80, "upstream": "bedrock"}, {"until": none, "upstream": "foundry-gpt"}]
       retention = standard
   ```

4. For the same answer with the configuration applied, run `aigw models explain gpt-6.1-sol --config aigw.yaml`.
   Its `route` line reads `bedrock until 80% of its quota, then foundry-gpt`.

A changed route applies to the next session.
A session that is running stays on the upstream it started on while that one is healthy.

## When two rules route the same model

Two `match` blocks, or two files, that route the same model in different ways are an error.
The request is refused with a message that names both rules.
To let two teams own two files, give each file models the other doesn't match, as [Lay out the policy tree](layout.md#split-a-policy-into-several-files) shows.

## Related

- [GatewayModel](../../reference/policies/gateway-model.md) defines `route`, `Step` and `until`.
- [`upstreams.<name>.quota`](../../reference/configuration.md#upstreamsnamequota) lists the settings of a quota.
- [Publish a short name or retire a model](names.md) covers the `serve` arms of the same block.
