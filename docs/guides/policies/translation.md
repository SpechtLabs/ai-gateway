---
title: Allow a format pair and drop a parameter
icon: mdi:swap-horizontal
---

Use this guide to decide which client formats may reach which upstream formats, and to remove a parameter that an upstream rejects.
A pair of formats without a rule of the kind `GatewayTranslation` is refused.

## Before you start

- A policy tree, as in [Lay out the policy tree](layout.md).
- The formats each of your models speaks at each upstream. `aigw models explain <model> --config aigw.yaml` prints them in the `formats` line.

## Allow a pair of formats

A client speaks one format, and an upstream speaks some for a model.

1. Open the translation policy.
   `policies/translation/main.sigil` of the example tree allows every pair:

   ```sigil
   policy gateway.translation: GatewayTranslation@1

   when from == to {
     pass(reason: same_format)
   }

   when from == messages and to == responses {
     translate(reason: claude_code_on_gpt, with: messages_to_responses)
   }

   when from == messages and to == chat {
     translate(reason: claude_code_on_open_models, with: messages_to_chat)
   }

   when from == responses and to == messages {
     translate(reason: codex_on_claude, with: responses_to_messages)
   }

   when from == responses and to == chat {
     translate(reason: codex_on_open_models, with: responses_to_chat)
   }

   when from == chat and to == messages {
     translate(reason: chat_clients_on_claude, with: chat_to_messages)
   }

   when from == chat and to == responses {
     translate(reason: chat_clients_on_gpt, with: chat_to_responses)
   }
   ```

2. Keep the rules for the pairs you want and remove the others.
   To keep Codex away from Claude, for example, remove the rule with `responses_to_messages`.

`pass` forwards a request that already has the upstream's format byte for byte.
`translate` names the translation, and `with` has to fit the two formats.
For a pair without a rule the gateway leaves that upstream out and asks the next one of the route.

## Drop a parameter an upstream rejects

Add a `drop` rule with the parameters to remove.
A rule can depend on the upstream, the model and the client:

```sigil
when upstream == "bedrock" and (model.name like "gpt-5*" or model.name like "gpt-6*") {
  drop(reason: bedrock_rejects_it, params: ["tool_choice"])
}

when client.name == "codex" and (model.name like "claude-*" or model.name in ["glm-5.3", "minimax-m2.5"]) {
  drop(reason: one_tool_call_at_a_time, params: ["parallel_tool_calls"])
}

when upstream in ["oracle", "oracle-dedicated"] {
  drop(reason: oracle_rejects_it, params: ["reasoning_effort", "reasoning.effort"])
}
```

A name with a dot is a path into the body, so `reasoning.effort` removes `effort` inside `reasoning`.
Every `drop` that applies counts.
Each dropped parameter is named on the trace and in the usage event, without its value.

## Test the rules

Add a case for the pair and the parameter to `policies/translation/main_test.yaml`:

```yaml
roots: GatewayTranslation
cases:
  - name: Codex reaches an open model with one tool call at a time
    input:
      from: responses
      to: chat
      client: { name: codex }
      model: { name: glm-5.3 }
      upstream: bedrock
    expect:
      outcome_in_order:
        - decision: translate
          reason: codex_on_open_models
          payload: { with: responses_to_chat }
        - decision: drop
          reason: one_tool_call_at_a_time
          payload: { params: [parallel_tool_calls] }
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

   It warns about a model whose route no format of a client reaches.
   With a translation policy that has the `pass` rule alone, the warning for a Claude model reads:

   ```text
   warning  A request for "claude-sonnet-5-5" in the format responses or chat reaches no upstream of the rule at models.sigil:4: no rule of the policy about translation names the pair.
   ```

   If you left the pair out on purpose, the warning is the confirmation.

3. Ask the policy about one pair:

   ```console
   $ echo '{"from": "responses", "to": "chat", "client": {"name": "codex"}, "model": {"name": "glm-5.3"}, "upstream": "bedrock"}' | aigw policy eval --policy gateway.translation policies
   gateway.translation: 2 decisions
     translate(reason: codex_on_open_models)  policies/translation/main.sigil:26:3 (gateway.translation)
       with = responses_to_chat
     drop(reason: one_tool_call_at_a_time)    policies/translation/main.sigil:42:3 (gateway.translation)
       params = ["parallel_tool_calls"]
   ```

## Related

- [Translating between API formats](../../understanding/translation.md) explains the three formats and what can't be translated.
- [GatewayTranslation](../../reference/policies/gateway-translation.md) lists the inputs, the conversions and the combinations that are errors.
- [Parameters a model refuses](../../understanding/failover.md#parameters-a-model-refuses) explains what the gateway does about a rejected parameter by itself.
