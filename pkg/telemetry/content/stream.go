package content

import (
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"
)

// isStream reports whether a text consists of server-sent events.
func isStream(text string) bool {
	start := strings.TrimLeft(text, "\r\n ")

	return strings.HasPrefix(start, "data:") || strings.HasPrefix(start, "event:") || strings.HasPrefix(start, ":")
}

// assemble joins the pieces of a streamed answer, because a name or a secret
// is usually spread over several events. It returns one text per content
// block and drops everything else, such as the events that repeat the text.
func assemble(stream string) []string {
	var places []string

	texts := map[string]*strings.Builder{}

	for line := range strings.SplitSeq(stream, "\n") {
		data, isData := strings.CutPrefix(strings.TrimSpace(line), "data:")
		if !isData || !json.Valid([]byte(data)) {
			continue
		}

		place, text := delta(gjson.Parse(data))
		if text == "" {
			continue
		}

		if texts[place] == nil {
			texts[place] = &strings.Builder{}
			places = append(places, place)
		}

		_, _ = texts[place].WriteString(text)
	}

	assembled := make([]string, 0, len(places))
	for _, place := range places {
		assembled = append(assembled, texts[place].String())
	}

	return assembled
}

// delta returns the text of an event and the block it belongs to.
func delta(event gjson.Result) (place, text string) {
	for _, field := range []string{"type", "item_id", "index", "output_index", "content_index", "summary_index"} {
		place += event.Get(field).Raw + " "
	}

	// Responses: {"type":"response.output_text.delta","delta":"..."}
	if change := event.Get("delta"); change.Type == gjson.String {
		return place, change.String()
	}

	// Messages: {"type":"content_block_delta","index":0,"delta":{"text":"..."}}
	// Chat Completions: {"choices":[{"index":0,"delta":{"content":"..."}}]}
	for _, path := range []string{
		"delta.text", "delta.thinking", "delta.partial_json",
		"choices.0.delta.content", "choices.0.delta.reasoning_content", "choices.0.delta.tool_calls.0.function.arguments",
	} {
		if part := event.Get(path); part.Type == gjson.String && part.String() != "" {
			call := event.Get("choices.0.delta.tool_calls.0.index").Raw

			return place + path + event.Get("choices.0.index").Raw + " " + call, part.String()
		}
	}

	return "", ""
}
