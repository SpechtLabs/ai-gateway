package convert

import (
	"errors"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/envelope"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/seal"
)

// maxDepth bounds the recursion. Real requests stay below 20.
const maxDepth = 200

// litellmItemID starts the item IDs that LiteLLM made up. Providers refuse
// them, and an ID is optional on everything a client sends.
const litellmItemID = "encitem_"

// walker goes through a request and collects edits.
type walker struct {
	sealer  *seal.Sealer
	request Request

	// opened holds the values that may be in the result.
	opened map[string]struct{}

	// verifying is set for the second time through, which must find nothing.
	verifying bool

	edits   []edit
	report  Report
	problem humane.Error
}

// verdict is what should happen to a value as a whole. Without one, only
// the edits inside it count.
type verdict struct {
	drop    bool
	replace []byte
}

// lostField is a member of an object whose value the target can't read.
type lostField struct {
	index   int
	key     string
	summary string
}

// root starts the walk.
func (walker *walker) root() {
	body := gjson.ParseBytes(walker.request.Body)
	if !body.IsObject() && !body.IsArray() {
		return
	}

	whole := walker.value(body, 0)

	if walker.problem == nil && (whole.drop || whole.replace != nil) {
		// The body is a single item instead of a request.
		walker.problem = newLeftoverError()
	}
}

// value looks at an object or an array.
func (walker *walker) value(value gjson.Result, depth int) verdict {
	if walker.problem != nil {
		return verdict{}
	}

	if depth > maxDepth {
		walker.problem = newNestingError()

		return verdict{}
	}

	if value.IsArray() {
		walker.array(value, depth)

		return verdict{}
	}

	return walker.object(value, depth)
}

// wanted reports whether a container needs a closer look.
func (walker *walker) wanted(value gjson.Result) bool {
	if !value.IsObject() && !value.IsArray() {
		return false
	}

	part := walker.request.Body[value.Index : value.Index+len(value.Raw)]

	return walker.request.Everything || mentions(part, walker.request.PlainArguments)
}

// array looks at every element and reports whether none is left.
func (walker *walker) array(value gjson.Result, depth int) bool {
	elements := partsOf(value)
	removed := make([]bool, len(elements))

	for index, element := range elements {
		if !walker.wanted(element.value) {
			continue
		}

		mark := len(walker.edits)

		switch result := walker.value(element.value, depth+1); {
		case result.drop:
			walker.edits = walker.edits[:mark]
			removed[index] = true
		case result.replace != nil:
			walker.edits = append(walker.edits[:mark], edit{start: element.start, end: element.end, text: result.replace})
		}
	}

	walker.edits = append(walker.edits, removals(elements, removed)...)

	return len(elements) > 0 && !slices.Contains(removed, false)
}

// object looks at every member and decides about the object.
func (walker *walker) object(value gjson.Result, depth int) verdict {
	members := partsOf(value)
	removed := unusableIDs(members)
	kind := kindOf(members)

	if walker.request.Everything && isNativeThinking(kind) {
		walker.report.Reasoning++

		return verdict{drop: true}
	}

	var lost []lostField

	for index, member := range members {
		if field, isLost := walker.text(kind, member); isLost {
			field.index = index
			lost = append(lost, field)
		}

		became := walker.member(kind, member, depth)
		if became == memberEmptied && hasKey(members, "role") {
			// A message without content is refused.
			return verdict{drop: true}
		}

		removed[index] = removed[index] || became == memberGone
	}

	if len(lost) > 0 && walker.problem == nil {
		return walker.convert(kind, members, removed, lost)
	}

	walker.edits = append(walker.edits, removals(members, removed)...)

	return verdict{}
}

// outcome is what became of a member that is a container.
type outcome int

const (
	memberKept outcome = iota
	memberGone
	memberEmptied
)

// member looks at an object or array inside an object.
func (walker *walker) member(kind string, member part, depth int) outcome {
	if opaque(member.key) || !walker.wanted(member.value) {
		return memberKept
	}

	if member.key == "tools" && walker.request.PlainArguments {
		walker.tools(member.value, "", depth)

		return memberKept
	}

	mark, searches := len(walker.edits), walker.report.Searches

	if member.value.IsArray() {
		emptied := walker.array(member.value, depth+1)

		if kind == "web_search_tool_result" && walker.report.Searches > searches {
			// Results without their encrypted part are refused, and so is a
			// search without any result block. An error is always valid.
			walker.report.Searches = searches + 1
			walker.edits = append(walker.edits[:mark], edit{start: member.value.Index, end: member.end, text: []byte(searchFailed)})

			return memberKept
		}

		if emptied && member.key == "content" {
			return memberEmptied
		}

		return memberKept
	}

	switch result := walker.value(member.value, depth+1); {
	case result.drop:
		walker.edits = walker.edits[:mark]

		return memberGone
	case result.replace != nil:
		walker.edits = append(walker.edits[:mark], edit{start: member.value.Index, end: member.end, text: result.replace})
	}

	return memberKept
}

// text looks at a string inside an object. The second result is true when
// the target can't read it.
func (walker *walker) text(kind string, member part) (lostField, bool) {
	if member.key == "arguments" && member.value.Type == gjson.String {
		walker.arguments(member.value)

		return lostField{}, false
	}

	encrypted := isEncryptedField(kind, member.key)
	if !isText(member.value) || (!encrypted && (isPlainText(member.key) || !seal.IsSealed(member.value.String()))) {
		return lostField{}, false
	}

	payload, summary, readable := walker.resolve(member.value.String())
	if !readable {
		return lostField{key: member.key, summary: summary}, true
	}

	if !walker.verifying {
		walker.edits = append(walker.edits, edit{start: member.value.Index, end: member.end, text: quote(payload)})
	}

	return lostField{}, false
}

// resolve returns the provider's value if the target can read it, and the
// portable summary if it can't.
func (walker *walker) resolve(value string) (payload, summary string, readable bool) {
	if walker.verifying {
		_, known := walker.opened[value]

		return value, "", known
	}

	content, openErr := walker.sealer.Open(value, walker.request.UserID)
	if openErr != nil {
		walker.unopened(openErr)

		return "", "", false
	}

	if (walker.request.Everything && !content.Origin.Shared) || !content.Origin.Readable(walker.request.Target) {
		walker.from(content.Origin)

		return "", content.Summary, false
	}

	walker.report.Opened++
	walker.opened[content.Payload] = struct{}{}

	return content.Payload, "", true
}

// unopened sorts out why a value couldn't be opened.
func (walker *walker) unopened(openErr humane.Error) {
	if _, isForeign := errors.AsType[*seal.ForeignError](openErr); isForeign {
		walker.report.Foreign++

		return
	}

	if _, isOther := errors.AsType[*seal.UserError](openErr); isOther {
		walker.problem = openErr

		return
	}

	walker.report.Unreadable++
}

// from remembers where a converted value came from.
func (walker *walker) from(origin envelope.Origin) {
	if !slices.Contains(walker.report.Origins, origin) {
		walker.report.Origins = append(walker.report.Origins, origin)
	}
}

// kindOf returns the type of an item, part or block.
func kindOf(members []part) string {
	for _, member := range members {
		if member.key == "type" {
			return member.value.String()
		}
	}

	return ""
}

// unusableIDs marks the IDs that only LiteLLM understands.
func unusableIDs(members []part) []bool {
	unusable := make([]bool, len(members))

	for index, member := range members {
		unusable[index] = member.key == "id" && member.value.Type == gjson.String && strings.HasPrefix(member.value.String(), litellmItemID)
	}

	return unusable
}

func hasKey(members []part, key string) bool {
	return slices.ContainsFunc(members, func(member part) bool { return member.key == key })
}
