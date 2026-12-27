---
title: Require zero retention or residency
icon: mdi:shield-check
---

Use this guide to write the rules that keep a model where nothing is stored, or a group's requests in one region.
They are rules of the kind `GatewayModel`, next to the routes.

## Before you start

- A model policy with routes, as in [Route a model with failover and a quota share](routing.md).
- Upstreams that can meet the requirement, with `residency` set in the configuration. [Keep data where it has to stay](../configure/data-rules.md) shows the configuration side.

## Ask for zero retention in a route

Add `retention: none` to the arm, as the arm for Fable in the example tree does:

```sigil
like "claude-fable-*" => route(reason: must_not_be_stored, via: [Step(upstream: "bedrock-zdr")], retention: none)
```

An upstream then qualifies only while the provider's own API confirms that it stores nothing.
[Zero data retention](../../understanding/data.md#zero-data-retention) describes the proof.

## State a requirement apart from the route

`require` states a requirement for a group of people, or for models that several arms route.
The example tree has two as comments in `policies/models/main.sigil`:

```sigil
when "eu-only" in user.groups {
  require(reason: eu_contract, residency: "eu")
}

when model.name like "claude-fable-*" {
  require(reason: checked_with_the_provider, retention: none, allow: ["future_field", "new_tool_*"])
}
```

The first allows only upstreams marked `residency: eu` in the configuration, for every model the people of `eu-only` call.
The second names request fields and tool types under `allow`.

## Allow a field or a tool type

Under `retention: none` the gateway refuses a field or a tool type it doesn't know to work without storage, with a 400 that names it.

1. Check the feature with the provider.
2. Add its name to `allow` in a `require` rule for the model, as in the second rule above.
   An entry can be a pattern, such as `new_tool_*`.

That needs no new release of the gateway.

## Know what a rule can't do

Every `require` that applies counts, and the strictest wins.
A rule states a requirement and can't switch one off.
Whether an upstream meets it right now is for the gateway to find out.

## Test the rules

Add a case for the people the requirement is for:

```yaml
roots: GatewayModel
cases:
  - name: the group eu-only stays in the EU
    input:
      user: { id: "entra:emil", groups: [eu-only] }
      model: { name: claude-sonnet-5-5 }
    expect:
      outcome_in_order:
        - decision: route
          reason: bedrock_first
        - decision: require
          reason: eu_contract
          payload: { residency: eu }
```

## Check that it worked

1. Check and test the tree:

   ```bash
   aigw policy check policies
   aigw policy test policies
   ```

2. Read what the rules ask of a model, with the configuration applied:

   ```bash
   aigw models explain claude-fable-5-2 --config aigw.yaml
   ```

   The `require` line reads `zero retention, needs a current proof` and names the rule.
   The command asks the rules for a person without groups, so a requirement for a group shows only in a test case.

3. After the tree is published, send a request and run `aigw usage explain <request ID>`.
   It lists every upstream of the route with the reason it was called or left out.

## Related

- [GatewayModel](../../reference/policies/gateway-model.md#requirements-add-up) defines how requirements add up.
- [What is logged and what never is](../../understanding/data.md#residency) explains residency.
