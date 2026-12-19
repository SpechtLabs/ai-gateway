package mockprovider

import (
	"maps"
	"strings"

	"github.com/tidwall/gjson"
)

// responses is OpenAI's Responses API.
type responses struct{}

var _ format = responses{}

func (responses) name() string { return "responses" }

func (responses) prompt(body gjson.Result) (text, opening string) {
	opening = body.Get("prompt_cache_key").String()
	if opening == "" {
		opening = body.Get("input.0").Raw
	}

	return raws(body, "instructions", "tools", "input"), opening
}

func (responses) conversation(body gjson.Result, vault vault) conversation {
	var found conversation

	input := body.Get("input")
	if input.Type == gjson.String {
		found.say(input.String())

		return found
	}

	for _, item := range input.Array() {
		kind := item.Get("type").String()

		switch {
		case kind == "compaction_trigger":
			found.compact = true
		case strings.Contains(kind, "compaction"):
			found.say("") // What was said before is done.
		case kind == "agent_message":
			found.say(agentMessage(item.Get("content"), vault))
		case strings.HasSuffix(kind, "_call_output"):
			found.result(item.Get("output"))
		case item.Get("role").String() == "user":
			found.say(textOf(item.Get("content")))
		}
	}

	return found
}

// agentMessage reads what another agent wrote, so that a script for a
// sub-agent only works if its message can be decrypted.
func agentMessage(content gjson.Result, vault vault) string {
	text := textOf(content)

	for _, part := range content.Array() {
		revealed, _ := vault.reveal(contentPrefix, part.Get("encrypted_content").String())
		text += "\n" + revealed
	}

	return text
}

func (responses) unreadable(body gjson.Result, vault vault, wording Wording) *problem {
	if value, foreign := vault.foreign(body.Get("input")); foreign {
		return encryptedProblem(value, wording)
	}

	return nil
}

func (responses) problem(refused problem) any { return openAIProblem(refused) }

func (responses responses) answer(exchange *exchange) {
	if exchange.streams() {
		responses.stream(exchange)

		return
	}

	output := []any{}
	for _, block := range exchange.reply.blocks {
		output = append(output, outputItem(exchange, block))
	}

	exchange.whole(responses, responseObject(exchange, id("resp_"), "completed", output))
}

// responseObject is the answer, or its state during a stream.
func responseObject(exchange *exchange, identifier, status string, output []any) map[string]any {
	object := map[string]any{
		"id": identifier, "object": "response", "created_at": exchange.provider.clock().Unix(), "status": status,
		"model": exchange.body.Get("model").String(), "output": output, "error": nil, "incomplete_details": nil,
		"instructions": nil, "metadata": map[string]any{}, "parallel_tool_calls": true, "store": false, "temperature": 1, "top_p": 1,
		"tool_choice": "auto", "tools": []any{}, "usage": nil,
	}

	if status == "completed" {
		object["usage"] = responsesUsage(exchange)
	}

	return object
}

func responsesUsage(exchange *exchange) map[string]any {
	reasoning := 0

	for _, block := range exchange.reply.blocks {
		if block.kind == blockReasoning {
			reasoning += len(block.pieces) * TokensPerChunk
		}
	}

	input, output := exchange.tokens.total(), exchange.reply.tokens()

	return map[string]any{
		"input_tokens": input, "input_tokens_details": map[string]int{"cached_tokens": exchange.tokens.cacheRead, "cache_write_tokens": exchange.tokens.cacheWrite},
		"output_tokens": output, "output_tokens_details": map[string]int{"reasoning_tokens": reasoning},
		"total_tokens": input + output,
	}
}

func includesEncrypted(body gjson.Result) bool {
	for _, name := range body.Get("include").Array() {
		if name.String() == "reasoning.encrypted_content" {
			return true
		}
	}

	return false
}

// outputItem returns the finished item for one part of the answer.
func outputItem(exchange *exchange, block block) map[string]any {
	keys := exchange.provider.vault

	switch block.kind {
	case blockReasoning:
		item := map[string]any{"type": "reasoning", "id": id("rs_"), "summary": []any{}}
		if summary := exchange.body.Get("reasoning.summary").String(); summary != "" && summary != "none" {
			item["summary"] = []any{summaryPart(block.text)}
		}

		if includesEncrypted(exchange.body) {
			item["encrypted_content"] = keys.hide(contentPrefix, block.text)
		}

		return item
	case blockCompaction:
		return map[string]any{"type": "compaction", "id": id("cmp_"), "encrypted_content": keys.hide(contentPrefix, block.text)}
	case blockSearch:
		return map[string]any{"type": "web_search_call", "id": id("ws_"), "status": "completed", "action": map[string]string{"type": "search", "query": block.text}}
	case blockCall:
		return callItem(block)
	case blockText:
	}

	return map[string]any{"type": "message", "id": id("msg_"), "status": "completed", "role": "assistant", "content": []any{textPart(block.text)}}
}

func callItem(block block) map[string]any {
	if block.tool.custom {
		return map[string]any{"type": "custom_tool_call", "id": id("ctc_"), "status": "completed", "call_id": id("call_"), "name": block.tool.name, "input": block.text}
	}

	item := map[string]any{"type": "function_call", "id": id("fc_"), "status": "completed", "call_id": id("call_"), "name": block.tool.name, "arguments": block.text}
	if block.tool.namespace != "" {
		item["namespace"] = block.tool.namespace
	}

	if len(block.tool.encrypted) > 0 {
		item["encrypted_function_args"] = block.tool.encrypted
	}

	return item
}

func textPart(text string) map[string]any {
	return map[string]any{"type": "output_text", "text": text, "annotations": []any{}, "logprobs": []any{}}
}

func summaryPart(text string) map[string]any {
	return map[string]any{"type": "summary_text", "text": text}
}

// responseStream numbers the events of one answer.
type responseStream struct {
	exchange *exchange
	sequence int
}

func (stream *responseStream) send(event string, data map[string]any) {
	data["type"], data["sequence_number"] = event, stream.sequence
	stream.sequence++
	stream.exchange.events.send(event, data)
}

func (responses) stream(exchange *exchange) {
	stream := &responseStream{exchange: exchange}
	identifier := id("resp_")
	output := []any{}

	exchange.events.fail = func() {
		failed := responseObject(exchange, identifier, "failed", output)
		failed["error"] = map[string]string{"code": "server_error", "message": "the mock was told to fail"}
		stream.send("response.failed", map[string]any{"response": failed})
	}

	stream.send("response.created", map[string]any{"response": responseObject(exchange, identifier, "in_progress", output)})
	stream.send("response.in_progress", map[string]any{"response": responseObject(exchange, identifier, "in_progress", output)})

	for index, block := range exchange.reply.blocks {
		item := outputItem(exchange, block)
		stream.send("response.output_item.added", map[string]any{"output_index": index, "item": started(item)})

		if !stream.deltas(index, item, block) {
			return
		}

		stream.send("response.output_item.done", map[string]any{"output_index": index, "item": item})
		output = append(output, item)
	}

	if exchange.events.end() {
		stream.send("response.completed", map[string]any{"response": responseObject(exchange, identifier, "completed", output)})
	}
}

// started is how an item looks before its deltas.
func started(finished map[string]any) map[string]any {
	item := maps.Clone(finished)
	if _, has := item["status"]; has {
		item["status"] = "in_progress"
	}

	for _, name := range []string{"arguments", "input"} {
		if _, has := item[name]; has {
			item[name] = ""
		}
	}

	for _, name := range []string{"content", "summary"} {
		if _, has := item[name]; has {
			item[name] = []any{}
		}
	}

	delete(item, "encrypted_function_args")

	return item
}

// deltas sends what comes between the start and the end of an item.
func (stream *responseStream) deltas(index int, item map[string]any, block block) bool {
	at := map[string]any{"output_index": index, "item_id": item["id"]}

	switch block.kind {
	case blockCompaction:
		return stream.exchange.events.next()
	case blockSearch:
		for _, state := range []string{"in_progress", "searching", "completed"} {
			stream.send("response.web_search_call."+state, with(at, "", nil))
		}

		return stream.exchange.events.next()
	case blockReasoning:
		if summary, _ := item["summary"].([]any); len(summary) == 0 {
			return true
		}

		at["summary_index"] = 0
		stream.send("response.reasoning_summary_part.added", with(at, "part", summaryPart("")))

		if !stream.pieces("response.reasoning_summary_text", "text", at, block) {
			return false
		}

		stream.send("response.reasoning_summary_part.done", with(at, "part", summaryPart(block.text)))

		return true
	case blockCall:
		if block.tool.custom {
			return stream.pieces("response.custom_tool_call_input", "input", at, block)
		}

		return stream.pieces("response.function_call_arguments", "arguments", at, block)
	case blockText:
	}

	at["content_index"] = 0
	stream.send("response.content_part.added", with(at, "part", textPart("")))

	if !stream.pieces("response.output_text", "text", at, block) {
		return false
	}

	stream.send("response.content_part.done", with(at, "part", textPart(block.text)))

	return true
}

// pieces sends the deltas of a text and then the whole.
func (stream *responseStream) pieces(event, field string, at map[string]any, block block) bool {
	for _, piece := range block.pieces {
		if !stream.exchange.events.next() {
			return false
		}

		stream.send(event+".delta", with(at, "delta", piece))
	}

	stream.send(event+".done", with(at, field, block.text))

	return true
}

// with returns a copy with one more field, if it has a name.
func with(fields map[string]any, name string, value any) map[string]any {
	extended := maps.Clone(fields)
	if name != "" {
		extended[name] = value
	}

	return extended
}

// compact is POST /v1/responses/compact. It never streams.
type compact struct{ responses }

var _ format = compact{}

func (compact) name() string { return "compact" }

func (compact) conversation(gjson.Result, vault) conversation { return conversation{compact: true} }

// answer keeps what the user said and adds the compaction, as OpenAI does.
func (compact compact) answer(exchange *exchange) {
	output := []any{}

	for _, item := range exchange.body.Get("input").Array() {
		if item.Get("role").String() == "user" {
			output = append(output, item.Value())
		}
	}

	for _, block := range exchange.reply.blocks {
		output = append(output, outputItem(exchange, block))
	}

	exchange.whole(compact, map[string]any{
		"id": id("resp_"), "object": "response.compaction", "created_at": exchange.provider.clock().Unix(),
		"output": output, "usage": responsesUsage(exchange),
	})
}
