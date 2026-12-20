package execute

import (
	"bytes"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

// cacheMarker is the field that asks Claude to cache everything up to the
// block it stands in, for five minutes. It follows a field, so it starts
// with the comma.
const cacheMarker = `,"cache_control":{"type":"ephemeral"}`

// cachePoints gives a Messages request cache markers, if it has none. They
// go where a translated request gets them: on the last tool, on the end of
// the system prompt and on the last two user turns, which is the four that
// Claude allows. The last turn is written for the next request, and the
// one before is where the previous request wrote.
//
// Each marker is inserted in front of a closing brace. A plain string has
// no place for one, so the system prompt and every turn of the user that is
// a plain string become the one text block they stand for. That goes for
// all of the user's turns and not only the two with a marker: a turn would
// otherwise be a block in one request and a string again in a later one,
// and nothing says that the provider's cache takes the two for the same.
//
// The same conversation gets the same bytes every time. Without the
// markers, a request is the beginning of the next one byte for byte, and
// the markers of the turns move along as they do when a client sets them.
//
// A request that mentions `cache_control` anywhere is left alone. That
// includes one that only talks about it, which costs nothing but the
// markers it would have got.
func cachePoints(object scan.Object) []scan.Change {
	if bytes.Contains(object.Source(), []byte(`"cache_control"`)) {
		return nil
	}

	var changes []scan.Change

	if tools := object.Get("tools"); tools.IsArray() {
		if marked, placed := markLast(tools.Raw); placed {
			changes = append(changes, scan.Change{Name: "tools", Raw: marked})
		}
	}

	if marked, placed := markContent(object.Get("system")); placed {
		changes = append(changes, scan.Change{Name: "system", Raw: marked})
	}

	if marked, placed := markTurns(object.Get("messages").Raw); placed {
		changes = append(changes, scan.Change{Name: "messages", Raw: marked})
	}

	return changes
}

// markLast puts the marker into the last object of a list.
func markLast(list string) (string, bool) {
	before, _, closed := strings.CutLast(list, "]")
	if !closed {
		return "", false
	}

	last := strings.TrimRight(before, " \t\r\n")
	if !strings.HasSuffix(last, "}") {
		return "", false
	}

	// An object without fields would start with the comma.
	inside := strings.TrimRight(last[:len(last)-1], " \t\r\n")
	if strings.HasSuffix(inside, "{") {
		return "", false
	}

	return inside + cacheMarker + list[len(last)-1:], true
}

// markContent puts the marker at the end of a system prompt or of a turn's
// content: into the last block of a list, or into the text block that a
// plain string stands for.
func markContent(content gjson.Result) (string, bool) {
	switch {
	case content.Type == gjson.String && content.Str != "":
		return blockOf(content, cacheMarker), true
	case content.IsArray():
		return markLast(content.Raw)
	default:
		return "", false
	}
}

// blockOf writes a plain string as the text block it stands for.
func blockOf(content gjson.Result, marker string) string {
	return `[{"type":"text","text":` + content.Raw + marker + `}]`
}

// markTurns marks the last two user turns of the messages, and writes the
// earlier ones that are plain strings as blocks.
func markTurns(messages string) (string, bool) {
	const perConversation = 2

	// The places of the contents of the user turns, the last ones last.
	type place struct {
		start   int
		content gjson.Result
	}

	var places []place

	gjson.Parse(messages).ForEach(func(_, message gjson.Result) bool {
		content := message.Get("content")
		// Without the place of the content in the list nothing can be
		// inserted, and the request goes out as it came.
		if message.Get("role").Str == "user" && within(messages, content) {
			places = append(places, place{start: content.Index, content: content})
		}

		return true
	})

	first := max(0, len(places)-perConversation)

	var (
		marked   strings.Builder
		position int
		changed  bool
	)

	marked.Grow(len(messages) + perConversation*len(cacheMarker) + len(places)*len(`[{"type":"text","text":}]`))

	for index, turn := range places {
		content, placed := markContent(turn.content)

		if index < first {
			content, placed = blockOf(turn.content, ""), turn.content.Type == gjson.String && turn.content.Str != ""
		}

		if !placed {
			continue
		}

		marked.WriteString(messages[position:turn.start])
		marked.WriteString(content)

		position, changed = turn.start+len(turn.content.Raw), true
	}

	marked.WriteString(messages[position:])

	return marked.String(), changed
}

// within reports whether a value lies in the text at the place it names.
func within(text string, value gjson.Result) bool {
	end := value.Index + len(value.Raw)

	return value.Index > 0 && end <= len(text) && len(value.Raw) > 0 && text[value.Index] == value.Raw[0] && text[end-1] == value.Raw[len(value.Raw)-1]
}
