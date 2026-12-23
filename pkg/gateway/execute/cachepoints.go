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

	return markAll(object, cacheMarker)
}

// cacheField is the field of a marker, and at the top of a request the one
// that asks Anthropic's API to place the markers itself.
const cacheField = "cache_control"

// explicitPoints does for a request what automatic caching does at
// Anthropic, where the provider doesn't have it: Bedrock's runtime endpoint
// answers "a 400 error for a top-level `cache_control` field". The field
// goes, and its value, with the lifetime the client chose, becomes the
// markers. A request that also sets markers of its own keeps exactly those.
// https://platform.claude.com/docs/en/build-with-claude/prompt-caching
// https://docs.aws.amazon.com/bedrock/latest/userguide/prompt-caching.html
func explicitPoints(object scan.Object) []scan.Change {
	automatic := object.Get(cacheField)
	if !automatic.IsObject() {
		return nil
	}

	removal := scan.Change{Name: cacheField}
	if bytes.Count(object.Source(), []byte(`"`+cacheField+`"`)) > 1 {
		return []scan.Change{removal}
	}

	return append(markAll(object, `,"`+cacheField+`":`+automatic.Raw), removal)
}

// markAll places the marker on the last tool, on the end of the system
// prompt and on the last two turns of the user.
func markAll(object scan.Object, marker string) []scan.Change {
	var changes []scan.Change

	if tools := object.Get("tools"); tools.IsArray() {
		if marked, placed := markLast(tools.Raw, marker); placed {
			changes = append(changes, scan.Change{Name: toolsField, Raw: marked})
		}
	}

	if marked, placed := markContent(object.Get("system"), marker); placed {
		changes = append(changes, scan.Change{Name: "system", Raw: marked})
	}

	if marked, placed := markTurns(object.Get("messages").Raw, marker); placed {
		changes = append(changes, scan.Change{Name: "messages", Raw: marked})
	}

	return changes
}

// markLast puts the marker into the last object of a list.
func markLast(list, marker string) (string, bool) {
	inside, rest, found := lastObject(list)
	if !found {
		return "", false
	}

	return inside + marker + rest, true
}

// lastObject cuts a list in front of the closing brace of its last object,
// which is where a marker goes. It finds nothing in a list that doesn't end
// with an object, and nothing in one that ends with an object without
// fields, where the marker would start with its comma.
func lastObject(list string) (inside, rest string, found bool) {
	before, _, closed := strings.CutLast(list, "]")
	if !closed {
		return "", "", false
	}

	last := strings.TrimRight(before, " \t\r\n")
	if !strings.HasSuffix(last, "}") {
		return "", "", false
	}

	inside = strings.TrimRight(last[:len(last)-1], " \t\r\n")
	if strings.HasSuffix(inside, "{") {
		return "", "", false
	}

	return inside, list[len(last)-1:], true
}

// markContent puts the marker at the end of a system prompt: into the last
// block of a list, or into the text block that a plain string stands for.
func markContent(content gjson.Result, marker string) (string, bool) {
	switch {
	case content.Type == gjson.String && content.Str != "":
		return blockStart + content.Raw + marker + blockEnd, true
	case content.IsArray():
		return markLast(content.Raw, marker)
	default:
		return "", false
	}
}

// A plain string becomes a text block between these two.
const (
	blockStart = `[{"type":"text","text":`
	blockEnd   = `}]`
)

// markedTurns is how many of the user's turns get a marker: the last ones.
const markedTurns = 2

// turn is the place of the content of one turn of the user in the messages.
type turn struct {
	start, end int
	text       bool
	list       bool
}

// turns writes the messages with the user's turns rewritten. It makes one
// pass over the messages and writes into one buffer, because it runs for
// every request of a conversation that may be megabytes long.
type turns struct {
	messages string
	out      strings.Builder
	position int
	changed  bool

	// The last turns of the user are held back until it is known that
	// they are the last, and so get a marker.
	held  [markedTurns]turn
	count int
}

// markTurns marks the last two user turns of the messages, and writes the
// earlier ones that are plain strings as blocks.
func markTurns(messages, marker string) (string, bool) {
	writer := turns{messages: messages}
	// Each of the user's turns can grow by the block around its string.
	writer.out.Grow(len(messages) + markedTurns*len(marker) + strings.Count(messages, `"user"`)*len(blockStart+blockEnd))

	gjson.Parse(messages).ForEach(writer.message)

	for index := range min(writer.count, markedTurns) {
		writer.write(writer.held[index], marker)
	}

	if !writer.changed {
		return "", false
	}

	writer.out.WriteString(messages[writer.position:])

	return writer.out.String(), true
}

// message takes the next message. A turn of the user pushes the oldest one
// that was held back out, which is then known not to be one of the last.
func (writer *turns) message(_, message gjson.Result) bool {
	if message.Get("role").Str != "user" {
		return true
	}

	content := message.Get("content")
	// Without the place of the content in the list nothing can be
	// inserted, and the turn goes out as it came.
	if !within(writer.messages, content) {
		return true
	}

	next := turn{
		start: content.Index, end: content.Index + len(content.Raw),
		text: content.Type == gjson.String && content.Str != "", list: content.IsArray(),
	}

	if writer.count >= markedTurns {
		writer.write(writer.held[0], "")
		copy(writer.held[:], writer.held[1:])
		writer.count--
	}

	writer.held[writer.count] = next
	writer.count++

	return true
}

// write writes everything up to a turn's content and then the content: a
// plain string as a block, and a list with the marker in its last block. An
// empty marker leaves a list as it is.
func (writer *turns) write(place turn, marker string) {
	raw := writer.messages[place.start:place.end]

	switch {
	case place.text:
		writer.out.WriteString(writer.messages[writer.position:place.start])
		writer.out.WriteString(blockStart)
		writer.out.WriteString(raw)
		writer.out.WriteString(marker)
		writer.out.WriteString(blockEnd)
	case place.list && marker != "":
		inside, rest, found := lastObject(raw)
		if !found {
			return
		}

		writer.out.WriteString(writer.messages[writer.position:place.start])
		writer.out.WriteString(inside)
		writer.out.WriteString(marker)
		writer.out.WriteString(rest)
	default:
		return
	}

	writer.position, writer.changed = place.end, true
}

// within reports whether a value lies in the text at the place it names.
func within(text string, value gjson.Result) bool {
	end := value.Index + len(value.Raw)

	return value.Index > 0 && end <= len(text) && len(value.Raw) > 0 && text[value.Index] == value.Raw[0] && text[end-1] == value.Raw[len(value.Raw)-1]
}
