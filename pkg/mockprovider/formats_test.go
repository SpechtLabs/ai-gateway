package mockprovider_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

// prepare returns a world whose providers a and bedrock answer at once.
func prepare(t *testing.T) fixture {
	t.Helper()

	world := start(t)
	world.put("/a/control/behavior", `{"chunkDelayMillis":0}`)
	world.put("/bedrock/control/behavior", `{"chunkDelayMillis":0}`)

	return world
}

func responsesRequest(input string) string {
	return `{"model":"gpt","stream":true,"store":false,"include":["reasoning.encrypted_content"],"reasoning":{"summary":"auto"},"prompt_cache_key":"k",` +
		`"tools":[{"type":"namespace","name":"collaboration","tools":[{"type":"function","name":"spawn_agent","parameters":{"type":"object","properties":{"name":{"type":"string"},"message":{"type":"string","encrypted":true}}}}]},` +
		`{"type":"custom","name":"apply_patch"},{"type":"web_search"}],"input":[` + input + `]}`
}

func userItem(text string) string {
	return fmt.Sprintf(`{"type":"message","role":"user","content":[{"type":"input_text","text":%q}]}`, text)
}

func last(answer answer) gjson.Result {
	events := answer.events()

	return events[len(events)-1]
}

func TestResponsesSequence(t *testing.T) {
	t.Parallel()

	const (
		begin     = "response.created response.in_progress "
		reasoning = "response.output_item.added response.reasoning_summary_part.added response.reasoning_summary_text.delta response.reasoning_summary_text.done response.reasoning_summary_part.done response.output_item.done "
		text      = "response.output_item.added response.content_part.added response.output_text.delta response.output_text.done response.content_part.done response.output_item.done "
		end       = "response.completed"
	)

	cases := []struct{ name, prompt, want, item, value string }{
		{name: "text", prompt: "[[say:exactly this]]", want: begin + reasoning + text + end, item: "output.1.content.0.text", value: "exactly this"},
		{
			name: "custom tool", prompt: `[[tool:apply_patch "*** Begin [[x]]\n"]]`,
			want: begin + reasoning + "response.output_item.added response.custom_tool_call_input.delta response.custom_tool_call_input.done response.output_item.done " + end,
			item: "output.1.input", value: "*** Begin [[x]]\n",
		},
		{
			name: "hosted search", prompt: "[[search:go]]",
			want: begin + reasoning + "response.output_item.added response.web_search_call.in_progress response.web_search_call.searching response.web_search_call.completed response.output_item.done " + text + end,
			item: "output.1.action.query", value: "go",
		},
		{name: "compaction", prompt: "[[compact]]", want: begin + "response.output_item.added response.output_item.done " + end, item: "output.0.type", value: "compaction"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			streamed := prepare(t).post("/a/v1/responses", responsesRequest(userItem(tc.prompt)))
			same(t, streamed.kinds(), tc.want)
			same(t, last(streamed).Get("response."+tc.item).String(), tc.value)

			for index, event := range streamed.events() {
				if event.Get("sequence_number").Int() != int64(index) {
					t.Errorf("event %d has number %s", index, event.Get("sequence_number"))
				}
			}
		})
	}
}

// TestEncryptedAcrossProviders walks through a Codex session with a sub-agent.
func TestEncryptedAcrossProviders(t *testing.T) {
	t.Parallel()

	world := prepare(t)
	prompt := userItem(`[[tool:spawn_agent {"name":"a","message":"[[say:I could read it]]"}]] [[say:done]]`)
	output := last(world.post("/a/v1/responses", responsesRequest(prompt))).Get("response.output")
	reasoning, call := output.Get("0"), output.Get("1")

	same(t, call.Get("encrypted_function_args").Raw+call.Get("namespace").String(), `["message"]collaboration`)

	secret := gjson.Get(call.Get("arguments").String(), "message").String()
	if !strings.HasPrefix(secret, "gAAAA") {
		t.Fatalf("the message is readable: %s", call)
	}

	// Codex drops the names of the encrypted arguments.
	replayed := fmt.Sprintf(`{"type":"function_call","call_id":"c","name":"spawn_agent","arguments":%q}`, call.Get("arguments").String())
	compaction := world.post("/a/v1/responses/compact", `{"model":"gpt","input":[`+userItem("hi")+`]}`).json("output.1").Raw

	cases := []struct{ name, input, say string }{
		{name: "reasoning", input: prompt + "," + reasoning.Raw + `,{"type":"function_call_output","call_id":"c","output":"ok"}`, say: "done"},
		{name: "argument", input: prompt + "," + replayed + `,{"type":"function_call_output","call_id":"c","output":"ok"}`, say: "done"},
		{name: "agent message", input: `{"type":"agent_message","content":[{"type":"input_text","text":"New task"},{"type":"encrypted_content","encrypted_content":"` + secret + `"}]}`, say: "I could read it"},
		{name: "compaction", input: compaction + "," + userItem("[[say:go on]]"), say: "go on"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			own := world.post("/a/v1/responses", responsesRequest(tc.input))
			world.expect(own, http.StatusOK, "response.completed")
			same(t, last(own).Get("response.output.1.content.0.text").String(), tc.say)

			world.expect(world.post("/b/v1/responses", responsesRequest(tc.input)), http.StatusBadRequest, `"code":"invalid_encrypted_content"`)
			world.expect(world.post("/bedrock/v1/responses", responsesRequest(tc.input)), http.StatusBadRequest, "invalid encrypted protected value")

			wrapped := strings.ReplaceAll(tc.input, "gAAAA", "aigw.sealed.v1.gAAAA")
			world.expect(world.post("/a/v1/responses", responsesRequest(wrapped)), http.StatusBadRequest, "could not be verified")
		})
	}
}

func messagesRequest(more, messages string) string {
	return `{"model":"claude","max_tokens":100,"thinking":{"type":"adaptive"},"tools":[{"name":"web_search","input_schema":{}},{"name":"Read","input_schema":{}}]` + more + `,"messages":[` + messages + `]}`
}

func TestMessagesToolLoop(t *testing.T) {
	t.Parallel()

	world := prepare(t)
	user := `{"role":"user","content":"[[search:go]] [[tool:Read {\"path\":\"a b\"}]]"}`

	streamed := world.post("/a/v1/messages", messagesRequest(`,"stream":true`, user))
	same(t, streamed.kinds(), "message_start content_block_start ping content_block_delta content_block_stop content_block_start content_block_delta content_block_stop content_block_start content_block_delta content_block_stop message_delta message_stop")
	world.expect(streamed, http.StatusOK, `"stop_reason":"tool_use"`)
	world.expect(streamed, http.StatusOK, "signature_delta")

	first := world.post("/a/v1/messages", messagesRequest("", user))
	same(t, first.json("content.#.name").Raw+first.json("content.1.input").Raw, `["Read","web_search"]{"path":"a b"}`)

	// The result ends the script, and a reminder next to it doesn't count.
	turns := user + `,{"role":"assistant","content":` + first.json("content").Raw + `},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"x","content":"found it"},{"type":"text","text":"reminder"}]}`
	second := world.post("/a/v1/messages", messagesRequest("", turns))
	same(t, second.json("content.1.text").String(), "The tool returned: found it")

	refusal := "messages.1.content.0: Invalid `signature` in `thinking` block"
	world.expect(world.post("/b/v1/messages", messagesRequest("", turns)), http.StatusBadRequest, refusal)

	changed := strings.Replace(turns, "The user wants", "The user hates", 1)
	world.expect(world.post("/a/v1/messages", messagesRequest("", changed)), http.StatusBadRequest, refusal)
}

func TestMessagesHostedSearch(t *testing.T) {
	t.Parallel()

	world := prepare(t)
	body := `{"model":"claude","tools":[{"type":"web_search_20250305","name":"web_search"}],"messages":[{"role":"user","content":"[[search:go]]"}]`

	found := world.post("/a/v1/messages", body+"}")
	same(t, found.json("content.#.type").Raw+found.json("usage.server_tool_use.web_search_requests").Raw, `["server_tool_use","web_search_tool_result","text"]1`)

	next := strings.TrimSuffix(body, "]") + `,{"role":"assistant","content":` + found.json("content").Raw + `},{"role":"user","content":"hi"}]}`
	world.expect(world.post("/a/v1/messages", next), http.StatusOK, "")
	world.expect(world.post("/b/v1/messages", next), http.StatusBadRequest, "encrypted_content")
}

func TestChat(t *testing.T) {
	t.Parallel()

	world := prepare(t)
	body := `{"model":"m","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"[[tool:get {\"a\":1}]]"}]}`

	streamed := world.post("/a/v1/chat/completions", body)
	world.expect(streamed, http.StatusOK, `"finish_reason":"tool_calls"`)
	world.expect(streamed, http.StatusOK, "data: [DONE]\n\n")

	arguments := ""
	for _, event := range streamed.events() {
		arguments += event.Get("choices.0.delta.tool_calls.0.function.arguments").String()
	}

	same(t, arguments, `{"a":1}`)

	if !last(streamed).Get("usage.prompt_tokens").Exists() {
		t.Error("no usage at the end")
	}
}

func TestSystemOne(t *testing.T) {
	t.Parallel()

	answered := start(t).post("/a/providers/microsoft/v1/systemone", `{"model":"m","state":"s","questions":{"team":{"type":"choice","criteria":{"b":"","a":""}},"bug":{"type":"noul"},"rank":{"type":"score","criteria":["low","high"]}}}`)
	same(t, answered.json("answers.team.choice").String()+answered.json("answers.bug.noul").Raw+answered.json("answers.rank.score").Raw, "a11")
}

func TestSimulatedCache(t *testing.T) {
	t.Parallel()

	world := prepare(t)
	long := userItem(strings.Repeat("word ", 200))
	usage := func(input string) (total, cached int64) {
		found := last(world.post("/a/v1/responses", responsesRequest(input))).Get("response.usage")

		return found.Get("input_tokens").Int(), found.Get("input_tokens_details.cached_tokens").Int()
	}

	before, cached := usage(long)
	if cached != 0 {
		t.Errorf("the first call had %d cached", cached)
	}

	if total, again := usage(long + "," + userItem("more")); again < before-2 || again > before || total <= before {
		t.Errorf("%d of %d cached after %d", again, total, before)
	}

	// Claude caches only with markers, which move from turn to turn.
	marked := func(text string) string {
		return `{"role":"user","content":[{"type":"text","text":"` + text + `","cache_control":{"type":"ephemeral"}}]}`
	}
	plain := strings.ReplaceAll(marked("hello"), `,"cache_control":{"type":"ephemeral"}`, "")

	first := world.post("/a/v1/messages", messagesRequest("", marked("hello"))).json("usage")
	second := world.post("/a/v1/messages", messagesRequest("", plain+","+marked("next"))).json("usage")
	written := first.Get("cache_creation_input_tokens").Int()

	if read := second.Get("cache_read_input_tokens").Int(); written == 0 || read < written-2 || read > written {
		t.Errorf("first %s, second %s", first, second)
	}

	if third := world.post("/a/v1/messages", messagesRequest("", plain)).json("usage"); third.Get("cache_read_input_tokens").Int() != 0 {
		t.Errorf("cached without a marker: %s", third)
	}
}
