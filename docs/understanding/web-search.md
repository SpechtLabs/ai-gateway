---
title: How web search works everywhere
icon: mdi:magnify
---

Claude Code and Codex ask the provider to search the web for them.
Anthropic and OpenAI do that for their own models.
Claude on Bedrock can't, and models behind Chat Completions, such as Kimi or GLM, have no such tool at all.
For those the gateway searches itself, through the service in [`webSearch`](../reference/configuration.md#websearch).
This follows the rule that the gateway [translates a feature where it can instead of stripping it](design-goals.md#translate-instead-of-strip).

## Who searches

| Client | The upstream has a web search | The upstream has none |
|---|---|---|
| Claude Code, or any client of Messages | The provider | The gateway |
| Codex, or any client of Responses | The provider | The gateway |
| Client of Chat Completions with `web_search_options` | The provider, if it is the same format | Refused with a 400 |

`capabilities.webSearch` of a model entry says whether the upstream has one.
Bedrock counts as having none.
AWS offers a search for newer GPT models in some US regions, but it needs the [`bedrock-websearch` permissions](https://docs.aws.amazon.com/bedrock/latest/userguide/security-web-search.html), and an answer may not say that it failed without them.
Grant them and set `capabilities.webSearch: true` to use it.

Whether the request is translated to another format makes no difference.

## What happens to a request

1. The gateway replaces the hosted tool with an ordinary function. The model sees it as `web_search` in Messages and as `search_web` in Responses, where GPT reserves the other name.
2. When the model calls it, the gateway runs the query and calls the model again with what it found. Several searches of one answer run at once.
3. The client sees one answer. Its searches look like the provider's own: `web_search_tool_result` blocks for Claude Code, `web_search_call` items for Codex.

If the model calls one of the client's tools next to a search, the answer ends there, as it would without a search, and the client goes on with the results in the conversation.

A search that fails doesn't fail the request.
The model is told, and answers without it.

## What the next turn sees

The client carries the results, since the gateway stores no conversation.
They are [sealed](failover.md#sealing) for the person who asked: in the result blocks of Messages, and in a `reasoning` item after the searches in Responses, which Codex keeps and sends back untouched.

On the next turn the gateway puts the call and its results back where they were, byte for byte, so the prompt cache still matches.
The results are plain text underneath, so they also survive [a move to another provider](failover.md#what-moves-and-what-is-lost).

## Searches that Codex runs itself

For the newer GPT models, Codex puts no hosted tool into its request.
It gives the model a tool of its own, `web.run`, and sends every use of it to `POST /v1/alpha/search`.
It does so only if the provider in its settings has `supports_standalone_web_search = true`, which `aigw setup codex` writes.

The gateway answers such a request with the same search service, for every model.
The request names the model of the conversation, and the same checks apply as for a request to it: who may use the model, budgets, secrets and data rules.
No provider is called.

`search_query` and `literature_search_query` work, with their domains and their age in days.
The commands that open a page, look into one or ask for the weather, prices or sports exist only at OpenAI, and the model is told so.
It doesn't need to open a page: the results come with the text that the search service has of it.

## Limits and settings

- `webSearch.maxUses` and the client's own limit, `max_uses` or `max_tool_calls`, bound the searches of a request. After the limit the model is told so, and in the end it has to answer without the tool.
- Allowed and blocked domains are checked against every result, whatever the search service returned.
- `search_context_size` decides how many results the model gets.
- `external_web_access: false` of Codex asks for an index instead of live pages. AgentCore always searches an index, so there is nothing to set.
- Requests that need [`retention: none`](data.md#zero-data-retention) get no search unless `webSearch.retention` says `none` as well.

## Cost

Every search costs `webSearch.pricePerThousand` divided by a thousand, and every call of the model costs what it costs, charged to the person's [budgets](budgets.md#what-a-request-costs).
The usage event has one entry with the sum, the number of searches and the number of calls.
What Codex is told about the input is the size of the last call alone, because it decides by that number when to compact.
