---
title: GatewayTranslation
order: 7
icon: mdi:swap-horizontal
---

A policy of the kind `GatewayTranslation` says whether the format a client speaks reaches the format an upstream speaks, and which parameters the upstream doesn't get.
The kind file is `policies/kinds/gateway_translation.sigil`, and the example is `policies/translation/main.sigil`.
[Allow a format pair and drop a parameter](../guides/policies.md#allow-a-format-pair-and-drop-a-parameter) shows how to write one.

```sigil
policy gateway.translation: GatewayTranslation@1
```

The gateway asks once per upstream of a request, with the client's format and the format the upstream speaks for the model.

## Inputs

| Input | Type | Meaning |
|---|---|---|
| `from` | `Format` | The format the client speaks |
| `to` | `Format` | The format the upstream gets |
| `client.name` | string | The program, such as `claude-code` or `codex`. The program's own claim |
| `client.version` | string | Its version, or empty |
| `client.entrypoint` | string | How it was started, such as `cli` or `vscode` |
| `model.name` | string | The model that answers |
| `model.requested` | string | The name the client sent |
| `model.groups` | list of strings | The groups of `modelGroups` the model belongs to |
| `upstream` | string | The name of the upstream from `upstreams` |

The policy sees no person.

## Types

| Enum | Values |
|---|---|
| `Format` | `messages`, `responses`, `chat`, `systemone` |
| `Conversion` | `messages_to_responses`, `messages_to_chat`, `responses_to_messages`, `responses_to_chat`, `chat_to_messages`, `chat_to_responses` |

## Decisions

| Decision | Field | Type | Meaning |
|---|---|---|---|
| `pass` | `reason` | any name | Forwards the request byte for byte. Only for `from == to` |
| `translate` | `reason` | any name | Why the pair is allowed |
| | `with` | `Conversion` | The translation, which has to fit the two formats |
| `drop` | `reason` | any name | Why the upstream doesn't get the parameters |
| | `params` | list of strings | Top-level request fields, or paths into them such as `reasoning.effort` |

The kind collects every rule that applies.
A `pass` or a `translate` allows the pair, and every `drop` that applies removes its parameters, in addition to those of the other rules.
Each dropped parameter is named on the trace and in the usage event, without its value.

Three combinations are errors, and the pair is then refused:

- a `pass` and a `translate` that both apply,
- a `pass` for two different formats,
- a `translate` whose `with` is for other formats than `from` and `to`.

## Without a rule

A pair that neither `pass` nor `translate` names is refused, so the upstream is left out of the request and the next one of the route is asked.
A `drop` alone allows nothing.
A tree without a policy of this kind lets no format reach an upstream.

## When a rule can't be evaluated

The pair counts as refused.
