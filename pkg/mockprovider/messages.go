package mockprovider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"

	"github.com/tidwall/gjson"
)

// statusOverloaded is Anthropic's own status.
const statusOverloaded = 529

// messages is Anthropic's Messages API.
type messages struct{}

var _ format = messages{}

func (messages) name() string { return "messages" }

func (messages) prompt(body gjson.Result) (text, opening string) {
	return raws(body, "tools", "system", "messages"), body.Get("messages.0").Raw
}

// conversation skips text next to a tool result: Claude Code puts reminders
// there.
func (messages) conversation(body gjson.Result, _ vault) conversation {
	var found conversation

	for _, message := range body.Get("messages").Array() {
		if message.Get("role").String() != "user" {
			continue
		}

		results := message.Get(`content.#(type=="tool_result")#`).Array()
		if len(results) == 0 {
			found.say(textOf(message.Get("content")))
		}

		for _, result := range results {
			found.result(result.Get("content"))
		}
	}

	return found
}

// unreadable checks the signatures of thinking blocks. Like Anthropic, it
// also refuses a block whose text was changed.
func (messages) unreadable(body gjson.Result, vault vault, _ Wording) *problem {
	for turn, message := range body.Get("messages").Array() {
		if !message.Get("content").IsArray() {
			continue
		}

		for index, block := range message.Get("content").Array() {
			if reason := unreadableBlock(block, vault); reason != "" {
				return &problem{status: http.StatusBadRequest, code: codeOf(http.StatusBadRequest), message: fmt.Sprintf("messages.%d.content.%d: %s", turn, index, reason)}
			}
		}
	}

	return nil
}

func unreadableBlock(block gjson.Result, vault vault) string {
	switch kind := block.Get("type").String(); kind {
	case "thinking":
		text, readable := vault.reveal(signaturePrefix, block.Get("signature").String())
		shown := block.Get("thinking").String()

		// The text is empty if the client asked to leave it out.
		if !readable || (shown != text && shown != "") {
			return "Invalid `signature` in `thinking` block"
		}
	case "redacted_thinking":
		return "Invalid `data` in `redacted_thinking` block" // The mock never makes one.
	default:
		// For search results the real wording isn't documented.
		if _, foreign := vault.foreign(block); foreign {
			return "Invalid `encrypted_content` in `" + kind + "` block"
		}
	}

	return ""
}

func (messages) problem(refused problem) any {
	kinds := map[int]string{
		http.StatusBadRequest: "invalid_request_error", http.StatusUnauthorized: "authentication_error", http.StatusForbidden: "permission_error",
		http.StatusNotFound: "not_found_error", http.StatusTooManyRequests: "rate_limit_error", statusOverloaded: "overloaded_error",
	}

	kind, known := kinds[refused.status]
	if !known {
		kind = "api_error"
	}

	return map[string]any{"type": "error", "error": map[string]string{"type": kind, "message": refused.message}}
}

func (messages messages) answer(exchange *exchange) {
	if exchange.streams() {
		messages.stream(exchange)

		return
	}

	content := []any{}
	for _, block := range exchange.reply.blocks {
		for _, finished := range messages.content(exchange, block) {
			content = append(content, finished)
		}
	}

	answer := messages.message(exchange, content, exchange.reply.tokens())
	answer["stop_reason"], answer["stop_details"] = stopReason(exchange.reply), stopDetails(exchange.reply)
	exchange.whole(messages, answer)
}

func (messages) message(exchange *exchange, content []any, output int) map[string]any {
	return map[string]any{
		"id": id("msg_"), "type": "message", "role": "assistant", "model": exchange.body.Get("model").String(),
		"content": content, "stop_reason": nil, "stop_sequence": nil, "usage": messagesUsage(exchange, output),
	}
}

// content returns the finished blocks for one part of the answer.
func (messages) content(exchange *exchange, block block) []map[string]any {
	keys := exchange.provider.vault

	switch block.kind {
	case blockReasoning:
		text := block.text
		if exchange.body.Get("thinking.display").String() == "omitted" {
			text = ""
		}

		return []map[string]any{{"type": "thinking", "thinking": text, "signature": keys.hide(signaturePrefix, block.text)}}
	case blockCall:
		return []map[string]any{{"type": "tool_use", "id": id("toolu_"), "name": block.tool.name, "input": json.RawMessage(block.text)}}
	case blockSearch:
		call := id("srvtoolu_")
		results := []any{}

		for _, page := range findPages(block.text, defaultResults) {
			results = append(results, map[string]any{
				"type": "web_search_result", "url": page.URL, "title": page.Title, "page_age": page.Published,
				"encrypted_content": keys.hide(contentPrefix, page.Text),
			})
		}

		return []map[string]any{
			{"type": "server_tool_use", "id": call, "name": webSearch, "input": map[string]string{"query": block.text}},
			{"type": "web_search_tool_result", "tool_use_id": call, "content": results},
		}
	case blockText, blockCompaction:
	}

	return []map[string]any{{"type": "text", "text": block.text}}
}

func (messages messages) stream(exchange *exchange) {
	send := func(event string, data map[string]any) {
		data["type"] = event
		exchange.events.send(event, data)
	}

	exchange.events.fail = func() {
		send("error", map[string]any{"error": map[string]string{"type": "overloaded_error", "message": "Overloaded"}})
	}

	send("message_start", map[string]any{"message": messages.message(exchange, []any{}, 1)})

	index := 0

	for _, block := range exchange.reply.blocks {
		for _, finished := range messages.content(exchange, block) {
			send("content_block_start", map[string]any{"index": index, "content_block": opened(finished)})

			if index == 0 {
				send("ping", map[string]any{})
			}

			for _, delta := range deltas(finished, block) {
				if !exchange.events.next() {
					return
				}

				send("content_block_delta", map[string]any{"index": index, "delta": delta})
			}

			send("content_block_stop", map[string]any{"index": index})

			index++
		}
	}

	if !exchange.events.end() {
		return
	}

	send("message_delta", map[string]any{
		"delta": map[string]any{"stop_reason": stopReason(exchange.reply), "stop_sequence": nil, "stop_details": stopDetails(exchange.reply)},
		"usage": messagesUsage(exchange, exchange.reply.tokens()),
	})
	send("message_stop", map[string]any{})
}

// opened is how a block looks before its deltas.
func opened(finished map[string]any) map[string]any {
	start := maps.Clone(finished)

	for _, name := range []string{"text", "thinking", "signature"} {
		if _, has := start[name]; has {
			start[name] = ""
		}
	}

	if _, has := start["input"]; has {
		start["input"] = map[string]any{}
	}

	return start
}

func deltas(finished map[string]any, block block) []map[string]string {
	kind, field, pieces := "text_delta", "text", block.pieces

	switch finished["type"] {
	case "thinking":
		kind, field = "thinking_delta", "thinking"

		if finished["thinking"] == "" {
			pieces = nil
		}
	case "tool_use":
		kind, field = "input_json_delta", "partial_json"
	case "server_tool_use":
		input, _ := json.Marshal(finished["input"])
		kind, field, pieces = "input_json_delta", "partial_json", []string{string(input)}
	case "web_search_tool_result":
		return nil
	}

	list := make([]map[string]string, 0, len(pieces)+1)
	for _, piece := range pieces {
		list = append(list, map[string]string{"type": kind, field: piece})
	}

	if signature, signed := finished["signature"].(string); signed {
		list = append(list, map[string]string{"type": "signature_delta", "signature": signature})
	}

	return list
}

// refusalCategory is the category of every refusal of the mock.
const refusalCategory = "cyber"

// stopDetails explain a refusal. Every other answer has none.
// https://platform.claude.com/docs/en/build-with-claude/refusals-and-fallback
func stopDetails(reply reply) any {
	if !reply.declined {
		return nil
	}

	return map[string]string{"type": "refusal", "category": refusalCategory, "explanation": "The mock was told to decline."}
}

func stopReason(reply reply) string {
	if reply.declined {
		return "refusal"
	}

	if reply.has(blockCall) {
		return "tool_use"
	}

	return "end_turn"
}

func messagesUsage(exchange *exchange, output int) map[string]any {
	usage := map[string]any{
		"input_tokens": exchange.tokens.input, "output_tokens": output, "cache_read_input_tokens": exchange.tokens.cacheRead,
		"cache_creation_input_tokens": exchange.tokens.cacheWrite,
		"cache_creation":              map[string]int{"ephemeral_5m_input_tokens": exchange.tokens.cacheWrite, "ephemeral_1h_input_tokens": 0},
	}

	if exchange.reply.has(blockSearch) {
		usage["server_tool_use"] = map[string]int{"web_search_requests": 1}
	}

	return usage
}

// countTokens only counts. It never fails on purpose.
func countTokens(provider *provider, plain http.ResponseWriter, request *http.Request) {
	body, writer, readable := provider.receive(plain, request, "count_tokens")
	if !readable {
		writeJSON(writer, http.StatusBadRequest, messages{}.problem(problem{status: http.StatusBadRequest, message: "The body is not a JSON object."}))

		return
	}

	provider.mutex.Lock()
	usage, _ := provider.cache.measure(messages{}, body, provider.behavior.FixedUsage)
	provider.mutex.Unlock()

	writeJSON(writer, http.StatusOK, map[string]int{"input_tokens": usage.total()})
}
