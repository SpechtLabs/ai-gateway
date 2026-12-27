---
title: Translating between API formats
icon: mdi:translate
---

Coding agents and model providers don't agree on one API.
Claude Code speaks Anthropic's Messages format and nothing else, Codex speaks OpenAI's Responses format and nothing else, and many other programs speak Chat Completions.
The models are split the same way: Claude is served through Messages, GPT through Responses, and most open models through Chat Completions.
A company that wants Codex to use Claude, or Claude Code to use GPT, needs something in the middle that speaks both.

The gateway is that something, and it holds two positions that pull against each other.
A request that needs no translation is not touched, down to the byte.
A request that needs one is translated in full, and what can't be carried over is reported and never dropped in silence.
This page explains both, and why a rule has to allow each pair of formats.

## The formats

| Format | Who sends it | Translated |
|---|---|---|
| Anthropic Messages | Claude Code, Anthropic's SDKs | To Responses and Chat Completions |
| OpenAI Responses | Codex, OpenAI's SDKs | To Messages and Chat Completions |
| OpenAI Chat Completions | Most other programs | To Messages and Responses |
| System One | Programs that ask for a decision | Never |

System One is the odd one.
It carries a `state` and named questions, doesn't stream, and has no counterpart in the other three, so a request in it reaches only an upstream that speaks it.
[Compatibility](../reference/compatibility.md#api-formats) has the paths.

## A request in its own format keeps its bytes

When the upstream speaks the client's format, the gateway forwards the original bytes.
It reads the body to find the fields it needs and edits in place: the `model` field gets the provider's name for the model, a parameter that a rule names is removed, and requests in OpenAI's formats get `store: false`.
It never decodes the body into a structure and writes it out again.

Decoding and encoding would be simpler to write.
It is avoided for three reasons.

**Unknown fields survive.**
A provider adds a field, a content block type or a beta, and a client starts to send it.
A gateway that decodes into its own structure loses what the structure doesn't know, so every new feature would wait for a release of the gateway.
Edited in place, such a field passes through untouched.

**The prompt cache depends on exact bytes.**
A provider caches a prefix of the conversation and recognises it by its bytes.
A body that was decoded and written again can differ in spacing or in the order of keys, and a prefix that differs is not found in the cache.

**Signed reasoning breaks on any change.**
Fable 5.2 answers with a 400 when anything in front of one of its thinking blocks has changed, the system prompt and the tools included.
So whatever the gateway does write into a request has to come out the same on every turn.

The answer comes back the same way: every event of a stream is sent on as it arrives, with encrypted reasoning sealed where [failover](failover.md#sealing) needs it.
[What the gateway changes](../reference/api.md#what-the-gateway-changes) lists every byte that can differ.

For the same reason translation is the fallback.
At an upstream that speaks several formats, the gateway asks in the client's own format first and considers the others only if the upstream doesn't speak it.
The one exception is a GPT model that reasons and gets tools through Chat Completions: it takes no tools with reasoning in that format, so the request goes out as Responses where the upstream has it.

## A request in another format is translated

```mermaid
flowchart LR
  M[Messages] --> IR((One internal<br/>representation))
  R[Responses] --> IR
  C[Chat Completions] --> IR
  IR --> M2[Messages]
  IR --> R2[Responses]
  IR --> C2[Chat Completions]
```

Three decoders and three encoders meet in one internal representation, which gives all six directions without six converters.
Each direction converts three things: the request, the answer, and the stream of events, because a coding agent renders a stream as it arrives and expects the events of its own format.
Error bodies are converted too, so a client shows a provider's error in the shape it knows.

A translation is more than renaming fields, because the formats disagree about how a conversation works.
Some of what the gateway does on the way:

- **Reasoning.** Codex always reaches Claude through translation, and Claude needs its signed thinking blocks back unchanged when a tool result follows. The gateway puts the original block into the sealed envelope of a Responses reasoning item, which Codex keeps and sends back, and unpacks it on the next turn.
- **Prompt caching.** A client of OpenAI's formats sets none of Anthropic's cache markers, so a translated Claude request would pay full price on every turn. The gateway adds the markers when it translates, with a lifetime of five minutes.
- **Output limit.** Where the upstream's format requires an output limit and the client sent none, the gateway sets the model's `defaultMaxOutput`.
- **System prompt.** Several system blocks become one system message for a model behind Chat Completions, because many open models refuse a second.
- **Tool search.** Codex can ask a model to search for tools. Translated, the search is an ordinary function, and the model's call comes back to Codex as the item it expects.

Each of these is recorded in the [trace of the request](request-path.md#why-a-request-went-where-it-went), as `translated`, `cache_points_added` or `default_max_output`.

## Translate instead of strip

Some things have no equivalent on the other side.
The easy answer is to leave them out, and a gateway that does so by habit produces requests that succeed and mean something else.
The gateway sorts what it can't carry into two classes and treats them differently.

A lost optimisation is dropped and recorded.
A cache hint that the other format can't express changes what the request costs and not what it asks, so the request goes on, and the usage event names the path of what was left out.
The names are recorded, never the values.

A lost meaning is an error.
A server-side tool that the other provider doesn't have, or a tool whose schema can't be expressed, would change what the model can do, so the client gets a 400 that names the feature before any provider is called.

Between the two lies work the gateway takes on itself.
A hosted web search has no equivalent at a model behind Chat Completions, and the gateway [runs the search itself](web-search.md) and hands the client results in the shape of its own format.
That is the meaning of the heading: where the gateway can supply what the other side lacks, it does that before it considers leaving anything out.

One exception is deliberate.
A `drop` rule of the translation policy removes a parameter that an upstream rejects, and it can depend on the upstream, the model and the client:

```sigil
when client.name == "codex" and model.name like "claude-*" {
  drop(reason: one_tool_call_at_a_time, params: ["parallel_tool_calls"])
}
```

This is the only way a meaningful parameter disappears without an error.
It is written down in a rule with a reason, and every use is on the trace of the request.

## What cannot be translated

- A System One request, in either direction.
- A compaction and a count of tokens. Both are operations of one format with no counterpart, so they reach only an upstream that speaks the client's format.
- A web search asked for through Chat Completions with `web_search_options`, when the upstream has none. The client gets a 400.
- Betas. A request that is translated loses its `Anthropic-Beta` list, with an entry among the dropped names, since another vendor's model has none of those features.
- A tool whose JSON Schema isn't an object at its root. Providers refuse such a schema with messages that don't name the tool, and the gateway doesn't rewrite a schema it can't know the meaning of.

A translation also can't carry what belongs to one format by design.
Claude's prompt caching and thinking belong to the Messages API, and OpenAI's reasoning models keep their reasoning between turns only in the Responses API.
A program that can speak several formats is therefore better off using each model through its own.
The gateway's model list says which API suits a model best, and `aigw setup` tells each program that can follow it; [What setup writes](../reference/client-setup.md) has the details.

## A rule has to allow each pair

The conversion itself is code in the gateway.
Whether a deployment uses it is a decision, and decisions are [policies](policies.md).
For every upstream of a request, the gateway asks the translation policy with the client's format and the format the upstream speaks for the model:

```sigil
policy gateway.translation: GatewayTranslation@1

when from == to {
  pass(reason: same_format)
}

when from == responses and to == messages {
  translate(reason: codex_on_claude, with: responses_to_messages)
}
```

`pass` forwards the request byte for byte, and `translate` names the conversion.
A pair without a rule is refused: the upstream is left out of the route for that request, with the reason `translation_not_allowed` in the trace, and the next upstream is asked.
If none is left, the request ends with a message that says why.

The policy exists because routing and translation are two questions.
A models policy that said "Claude from Codex goes to Bedrock, translated" would repeat the translation in every route.
Stated once in its own policy, a pair is allowed for every model at once, and the models policy only says where a model runs.

It is the same default as for access and routing: without a rule, nothing is opened.
`aigw config validate` warns about every model that such a gap would break, so a missing pair shows up before a deployment and not as a refused request.
[Allow a format pair and drop a parameter](../guides/policies/translation.md) is the guide, and [GatewayTranslation](../reference/policies/gateway-translation.md) the reference.

## What translation costs

A translated request is decoded and written again, so it has none of the guarantees of the section about bytes.
A field the internal representation doesn't know is not passed on; it is dropped and named, or refused.
A new feature of a provider therefore works at once for clients of that provider's format and needs a release of the gateway for everybody else.

The six directions are six sets of behaviour to keep right for requests, answers and streams.
They are tested with golden files and fuzzing, on streams that were written from the providers' documentation; [Compatibility](../reference/compatibility.md) says which combinations ran against the real programs.
