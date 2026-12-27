---
title: Keep data where it has to stay
icon: mdi:shield-lock
---

Use this guide when a model must run only where nothing is stored, or when some people's prompts must stay in one region.
Both are rules of the kind `GatewayModel`, and the gateway checks them before a prompt leaves it.

## Before you start

- An upstream that meets the requirement: one whose provider confirms zero data retention, or one in the region you need.
- A policy of the kind `GatewayModel` that routes your models, as in [Add providers and models](providers-and-models.md#route-the-model).

## Mark where each upstream keeps data

Set `residency` on every upstream in the configuration:

```yaml
upstreams:
  bedrock-eu:
    type: bedrock
    region: eu-central-1
    profileScope: eu
    residency: eu
    models:
      - model: claude-sonnet-5-5
```

A rule that asks for `residency: "eu"` allows only upstreams marked `residency: eu`.

## Require zero retention for a model

Ask for it in the route of the model:

```sigil
policy gateway.models: GatewayModel@1

match model.name {
  like "claude-fable-*" => route(reason: must_not_be_stored, via: [Step(upstream: "bedrock-zdr")], retention: none)
  like "claude-*" => route(reason: bedrock_first, via: [Step(upstream: "bedrock"), Step(upstream: "foundry-claude")])
}
```

`retention: none` is strict in two ways.
An upstream qualifies only while the provider's own API confirms that it stores nothing.
And a request that uses a field or a tool type the gateway doesn't know to be free of storage is refused with a 400 that names it.
[Zero data retention](../../understanding/data.md#zero-data-retention) describes the proof.

## Require a region for a group

A `require` rule adds a requirement for some people or models, apart from the route:

```sigil
when "eu-only" in user.groups {
  require(reason: eu_contract, residency: "eu")
}
```

Every requirement that applies counts, and the strictest wins.

## Allow a feature you checked with the provider

Once you have checked a new request field or tool type with the provider, allow it in a rule.
That needs no new release of the gateway:

```sigil
when model.name like "claude-fable-*" {
  require(reason: checked_with_the_provider, retention: none, allow: ["future_field", "new_tool_*"])
}
```

## Check that it worked

1. Check the policies and validate the configuration against them:

   ```bash
   aigw policy check policies
   aigw config validate --config aigw.yaml
   ```

2. Read what the rules ask of the model:

   ```console
   $ aigw models explain claude-fable-5-2 --config aigw.yaml
   ...
     residency             global                                 config
     route                 bedrock-zdr                            policies (models/main.sigil:21, must_not_be_stored)
     require               zero retention, needs a current proof  policies (models/main.sigil:21, must_not_be_stored)
   ```

   A model without a requirement shows `retention  no rule` in place of the `require` line.
   `models explain` asks the rules for a person without groups, so a requirement for a group doesn't show there.
   Write a test case for it, as [Require zero retention or residency](../policies/retention.md#test-the-rules) shows.

3. After the rollout, send a request and run `aigw usage explain <request ID>`.
   It lists every upstream of the route with the reason it was called or left out.

## Related

- [Require zero retention or residency](../policies/retention.md) goes through the rules in the example policy tree.
- [What is logged and what never is](../../understanding/data.md) explains what the gateway itself keeps.
- [GatewayModel](../../reference/policies/gateway-model.md#requirements-add-up) defines how requirements add up.
