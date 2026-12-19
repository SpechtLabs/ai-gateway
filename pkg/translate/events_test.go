package translate_test

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// event is one server-sent event of a converted stream.
type event struct {
	name string
	data string
}

func parseEvents(t *testing.T, content []byte) []event {
	t.Helper()

	var events []event

	for block := range strings.SplitSeq(strings.TrimSuffix(string(content), "\n\n"), "\n\n") {
		if strings.HasPrefix(block, ":") || block == "" {
			continue
		}

		parsed := event{}

		for line := range strings.SplitSeq(block, "\n") {
			switch {
			case strings.HasPrefix(line, "event: "):
				parsed.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				parsed.data = strings.TrimPrefix(line, "data: ")
			default:
				t.Errorf("unexpected line %q", line)
			}
		}

		if parsed.data != "[DONE]" && !gjson.Valid(parsed.data) {
			t.Errorf("data is not JSON: %s", parsed.data)
		}

		events = append(events, parsed)
	}

	return events
}

// checkEvents checks the rules that the client's SDK relies on.
func checkEvents(t *testing.T, format protocol.Format, content []byte) {
	t.Helper()

	events := parseEvents(t, content)
	if len(events) == 0 {
		t.Fatal("no events")
	}

	last := events[len(events)-1]

	switch format {
	case protocol.FormatMessages:
		if last.name != "message_stop" && last.name != "error" {
			t.Errorf("the last event is %s", last.name)
		}

		checkBlocks(t, events)
	case protocol.FormatResponses:
		if last.name != "response.completed" && last.name != "response.incomplete" && last.name != "response.failed" {
			t.Errorf("the last event is %s", last.name)
		}

		checkItems(t, events)
	case protocol.FormatChat, protocol.FormatSystemOne:
		if last.data != "[DONE]" && !gjson.Get(last.data, "error").Exists() {
			t.Errorf("the last event is %s", last.data)
		}
	}
}

// checkBlocks checks that blocks of a Messages stream don't overlap.
func checkBlocks(t *testing.T, events []event) {
	t.Helper()

	open, next := false, int64(0)

	for _, current := range events {
		if gjson.Get(current.data, "type").String() != current.name {
			t.Errorf("the name %s doesn't match the data", current.name)
		}

		if !strings.HasPrefix(current.name, "content_block_") {
			continue
		}

		if index := gjson.Get(current.data, "index").Int(); index != next {
			t.Errorf("%s has index %d, want %d", current.name, index, next)
		}

		switch current.name {
		case "content_block_start":
			if open {
				t.Error("two blocks are open")
			}

			open = true
		case "content_block_delta":
			if !open {
				t.Error("a delta outside of a block")
			}
		case "content_block_stop":
			open = false
			next++
		}
	}
}

// checkItems checks the numbers and that the pieces of each item add up to
// the item that Codex keeps.
func checkItems(t *testing.T, events []event) {
	t.Helper()

	received := ""

	for index, current := range events {
		if got := gjson.Get(current.data, "sequence_number").Int(); got != int64(index) {
			t.Errorf("event %d has the number %d", index, got)
		}

		switch current.name {
		case "response.output_item.added":
			received = ""
		case "response.output_item.done":
			item := gjson.Get(current.data, "item")

			want := item.Get("content.0.text").String() + item.Get("content.0.refusal").String() +
				item.Get("arguments").String() + item.Get("input").String()
			if received != want {
				t.Errorf("the pieces are %q, the item has %q", received, want)
			}
		case "response.output_text.delta", "response.refusal.delta", "response.function_call_arguments.delta",
			"response.custom_tool_call_input.delta":
			received += gjson.Get(current.data, "delta").String()
		}
	}
}
