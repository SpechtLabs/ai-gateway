package mockprovider

import (
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
)

// chat is Chat Completions. Models other than GPT return their reasoning in
// `reasoning_content`, and like DeepSeek's they want it back.
type chat struct{}

var _ format = chat{}

func (chat) name() string { return "chat" }

func (chat) prompt(body gjson.Result) (text, opening string) {
	opening = body.Get("prompt_cache_key").String()
	if opening == "" {
		opening = body.Get(`messages.#(role=="user")`).Raw
	}

	return raws(body, "tools", "messages"), opening
}

func (chat) conversation(body gjson.Result, _ vault) conversation {
	var found conversation

	for _, message := range body.Get("messages").Array() {
		switch message.Get("role").String() {
		case "user":
			found.say(textOf(message.Get("content")))
		case "tool":
			found.result(message.Get("content"))
		}
	}

	return found
}

func (chat) unreadable(body gjson.Result, vault vault, wording Wording) *problem {
	if value, foreign := vault.foreign(body.Get("messages")); foreign {
		return encryptedProblem(value, wording)
	}

	return nil
}

func (chat) problem(refused problem) any { return openAIProblem(refused) }

func (chat chat) answer(exchange *exchange) {
	if exchange.streams() {
		chat.stream(exchange)

		return
	}

	message := map[string]any{"role": "assistant", "content": nil, "refusal": nil}

	var calls []any

	for _, block := range exchange.reply.blocks {
		switch block.kind {
		case blockText:
			message["content"] = block.text
		case blockCall:
			calls = append(calls, map[string]any{"id": id("call_"), "type": "function", "function": map[string]string{"name": block.tool.name, "arguments": block.text}})
		case blockReasoning:
			if showsReasoning(exchange) {
				message["reasoning_content"] = block.text
			}
		case blockSearch, blockCompaction:
		}
	}

	if len(calls) > 0 {
		message["tool_calls"] = calls
	}

	answer := chatObject(exchange, id("chatcmpl-"), "chat.completion")
	answer["choices"] = []any{map[string]any{"index": 0, "message": message, "logprobs": nil, "finish_reason": finishReason(exchange.reply)}}
	answer["usage"] = chatUsage(exchange)
	exchange.whole(chat, answer)
}

func (chat) stream(exchange *exchange) {
	identifier := id("chatcmpl-")
	withUsage := exchange.body.Get("stream_options.include_usage").Bool()

	send := func(choices []any, usage any) {
		chunk := chatObject(exchange, identifier, "chat.completion.chunk")
		chunk["choices"] = choices

		if withUsage {
			chunk["usage"] = usage
		}

		exchange.events.send("", chunk)
	}

	delta := func(fields map[string]any, finish any) {
		send([]any{map[string]any{"index": 0, "delta": fields, "logprobs": nil, "finish_reason": finish}}, nil)
	}

	exchange.events.fail = func() { exchange.events.send("", openAIProblem(forced(500))) }

	delta(map[string]any{"role": "assistant", "content": "", "refusal": nil}, nil)

	calls := 0

	for _, block := range exchange.reply.blocks {
		piece := func(text string) map[string]any { return map[string]any{"content": text} }

		switch block.kind {
		case blockText:
		case blockCall:
			index := calls
			calls++

			delta(map[string]any{"tool_calls": []any{map[string]any{
				"index": index, "id": id("call_"), "type": "function", "function": map[string]string{"name": block.tool.name, "arguments": ""},
			}}}, nil)

			piece = func(text string) map[string]any {
				return map[string]any{"tool_calls": []any{map[string]any{"index": index, "function": map[string]string{"arguments": text}}}}
			}
		case blockReasoning:
			if !showsReasoning(exchange) {
				continue
			}

			piece = func(text string) map[string]any { return map[string]any{"reasoning_content": text} }
		case blockSearch, blockCompaction:
			continue
		}

		for _, text := range block.pieces {
			if !exchange.events.next() {
				return
			}

			delta(piece(text), nil)
		}
	}

	if !exchange.events.end() {
		return
	}

	delta(map[string]any{}, finishReason(exchange.reply))

	if withUsage {
		send([]any{}, chatUsage(exchange))
	}

	exchange.events.raw("", "[DONE]")
}

func showsReasoning(exchange *exchange) bool {
	return !known.IsGPT(exchange.body.Get("model").String())
}

func chatObject(exchange *exchange, identifier, kind string) map[string]any {
	return map[string]any{
		"id": identifier, "object": kind, "created": exchange.provider.clock().Unix(), "model": exchange.body.Get("model").String(),
	}
}

func finishReason(reply reply) string {
	if reply.has(blockCall) {
		return "tool_calls"
	}

	return "stop"
}

func chatUsage(exchange *exchange) map[string]any {
	prompt, completion := exchange.tokens.total(), exchange.reply.tokens()

	return map[string]any{
		"prompt_tokens": prompt, "completion_tokens": completion, "total_tokens": prompt + completion,
		"prompt_tokens_details": map[string]int{"cached_tokens": exchange.tokens.cacheRead},
	}
}
