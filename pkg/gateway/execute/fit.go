package execute

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

const (
	// searchTool and advisorTool start the types of tools that a provider
	// runs itself. The rest of a type is its date.
	searchTool  = "web_search"
	advisorTool = "advisor_"

	// toolsField is where every format lists the tools.
	toolsField = "tools"

	// maxMetadata and maxMetadataValue are Bedrock's limits, see unfit.
	maxMetadata      = 16
	maxMetadataValue = 256
)

// fit removes the tools an upstream doesn't have. Agents offer them with
// every request, whichever model it is for, so refusing the request would
// make the model useless to them. The model just doesn't get to use them.
//
// The body is in the format of the upstream. It is only read if it mentions
// one of the tools, and the same tools give the same bytes on every turn.
func (run *run) fit(candidate decide.Candidate, result *prepared) humane.Error {
	target := candidate.Target
	native := candidate.Format == protocol.FormatMessages

	noAdvisor := target.NoAdvisor && native && bytes.Contains(result.body, []byte("advisor"))
	loose := run.plain && native && bytes.Contains(result.body, []byte(`"strict"`))
	basic := target.BasicSearch && target.WebSearch && native && bytes.Contains(result.body, []byte(`"`+searchTool+`_`))

	var missing []string

	for _, prefix := range target.MissingTools {
		if native && bytes.Contains(result.body, []byte(`"`+prefix)) {
			missing = append(missing, prefix)
		}
	}

	if !noAdvisor && !loose && !basic && len(missing) == 0 {
		return nil
	}

	object, parseErr := parsed(run, result.body)
	if parseErr != nil {
		return parseErr
	}

	changes, fitErr := run.trim(object, trimming{advisor: noAdvisor, strict: loose, missing: missing, basic: basic})
	if fitErr != nil {
		return fitErr
	}

	if noAdvisor {
		if change, found := withoutAdvice(object.Get("messages")); found {
			changes = append(changes, change)
			run.drop("messages." + advisorTool + "tool_result")

			// Claude's reasoning belongs to the conversation it was written
			// in, and that one just changed.
			run.rewritten = true
		}
	}

	if len(changes) > 0 {
		result.body = object.Edit(changes...)
	}

	return nil
}

// withoutSearch removes the web search where nobody can run it, because the
// configuration has no search service, or none that keeps nothing.
func (run *run) withoutSearch(result *prepared) humane.Error {
	object, parseErr := parsed(run, result.body)
	if parseErr != nil {
		return parseErr
	}

	changes, trimErr := run.trim(object, trimming{search: true})
	if trimErr != nil {
		return trimErr
	}

	result.body = object.Edit(changes...)

	return nil
}

// trimming says what has to go from the tools of a request.
type trimming struct {
	search, advisor bool

	// strict removes the field of that name from the tools that stay.
	strict bool

	// missing start the types of other tools that go.
	missing []string

	// basic gives a web search its first version.
	basic bool
}

// dropped reports whether a tool goes.
func (trimming trimming) dropped(tool gjson.Result) bool {
	kind := tool.Get("type").String()

	return (trimming.search && strings.HasPrefix(kind, searchTool)) || (trimming.advisor && strings.HasPrefix(kind, advisorTool)) ||
		slices.ContainsFunc(trimming.missing, func(prefix string) bool { return strings.HasPrefix(kind, prefix) })
}

// trim returns the changes to the tools. A request that is only about a web
// search is refused, because an answer without one would be made up.
func (run *run) trim(object scan.Object, trimming trimming) ([]scan.Change, humane.Error) {
	var (
		kept    []string
		marker  string
		changed bool
	)

	choice, tools := object.Get("tool_choice"), object.Get(toolsField).Array()
	chosen := false

	for _, tool := range tools {
		if !trimming.dropped(tool) {
			raw, loosened := run.loosened(tool, trimming)
			kept, changed = append(kept, raw), changed || loosened

			continue
		}

		kind := tool.Get("type").String()
		chosen = chosen || demanded(choice, tool)

		if strings.HasPrefix(kind, searchTool) && (demanded(choice, tool) || len(tools) == 1) {
			return nil, noSearch(run.job.Request.Model)
		}

		run.drop("tools." + kind)

		// The cache point of the last tool covers those before it as well.
		if point := tool.Get("cache_control"); point.IsObject() {
			marker = point.Raw
		}

		changed = true
	}

	if !changed {
		return nil, nil
	}

	if len(kept) == 0 {
		return []scan.Change{{Name: toolsField}, {Name: "tool_choice"}}, nil
	}

	last := len(kept) - 1
	kept[last] = withPoint(kept[last], marker)

	changes := []scan.Change{{Name: toolsField, Raw: "[" + strings.Join(kept, ",") + "]"}}

	if chosen {
		changes = append(changes, scan.Change{Name: "tool_choice"})
	}

	return changes, nil
}

// loosened returns a tool that stays, and whether its schema was strict.
func (run *run) loosened(tool gjson.Result, trimming trimming) (string, bool) {
	if kind := tool.Get("type").String(); trimming.basic && strings.HasPrefix(kind, searchTool+"_") && kind != basicSearch {
		if raw, basic := downgraded(tool); basic {
			run.drop("tools." + kind)

			return raw, true
		}
	}

	if !trimming.strict {
		return tool.Raw, false
	}

	raw, loosened := without(tool, "strict")
	if loosened {
		run.drop("tools.strict")
	}

	return raw, loosened
}

// basicSearch is the first version of Anthropic's web search, and the only
// one that Foundry's deployments on Azure run.
const basicSearch = "web_search_20250305"

// basicFields are what the first version of the web search takes.
// https://platform.claude.com/docs/en/agents-and-tools/tool-use/web-search-tool
func basicFields() []string {
	return []string{"type", "name", "max_uses", "allowed_domains", "blocked_domains", "user_location", "cache_control"}
}

// downgraded returns a web search as its first version, which asks for the
// same search without the filtering of the results that came later. A
// search that sets anything the first version doesn't know stays as it is,
// and the provider answers.
func downgraded(tool gjson.Result) (string, bool) {
	known := true

	tool.ForEach(func(key, _ gjson.Result) bool {
		known = slices.Contains(basicFields(), key.String())

		return known
	})

	if !known {
		return tool.Raw, false
	}

	fields, parseErr := scan.Parse([]byte(tool.Raw))
	if parseErr != nil {
		return tool.Raw, false
	}

	return string(fields.Edit(scan.Text("type", basicSearch))), true
}

// withPoint puts a cache point on a tool that has none of its own.
func withPoint(raw, point string) string {
	if point == "" || gjson.Get(raw, "cache_control").Exists() {
		return raw
	}

	tool, parseErr := scan.Parse([]byte(raw))
	if parseErr != nil {
		return raw
	}

	return string(tool.Edit(scan.Change{Name: "cache_control", Raw: point}))
}

func noSearch(model string) humane.Error {
	return humane.New(fmt.Sprintf("Web search isn't available for %q here.", model), "Turn web search off or use another model.")
}

// demanded reports whether the request makes the model call this very tool.
// Anthropic's API names it, OpenAI's gives its type.
func demanded(choice, tool gjson.Result) bool {
	if !choice.IsObject() {
		return false
	}

	name := choice.Get("name").String()

	return (name != "" && name == tool.Get("name").String()) || choice.Get("type").String() == tool.Get("type").String()
}

// without returns an object without one of its fields, and whether it had it.
func without(object gjson.Result, name string) (string, bool) {
	if !object.Get(name).Exists() {
		return object.Raw, false
	}

	fields, parseErr := scan.Parse([]byte(object.Raw))
	if parseErr != nil {
		return object.Raw, false
	}

	return string(fields.Edit(scan.Change{Name: name})), true
}

// withoutAdvice removes the calls of the advisor and its answers from a
// conversation that began at a provider that has it. Anthropic's API takes
// those blocks only together with the advisor's beta.
// https://platform.claude.com/docs/en/agents-and-tools/tool-use/advisor-tool
func withoutAdvice(messages gjson.Result) (scan.Change, bool) {
	kept, changed := make([]string, 0, len(messages.Array())), false

	for _, message := range messages.Array() {
		blocks, found := adviceFree(message.Get("content"))
		if !found {
			kept = append(kept, message.Raw)

			continue
		}

		changed = true

		fields, parseErr := scan.Parse([]byte(message.Raw))
		if parseErr != nil || len(blocks) == 0 {
			continue // A message without content is refused, and one missing isn't.
		}

		kept = append(kept, string(fields.Edit(scan.Change{Name: "content", Raw: "[" + strings.Join(blocks, ",") + "]"})))
	}

	return scan.Change{Name: "messages", Raw: "[" + strings.Join(kept, ",") + "]"}, changed
}

// adviceFree returns the blocks that stay, and whether any don't.
func adviceFree(content gjson.Result) ([]string, bool) {
	if !content.IsArray() {
		return nil, false
	}

	list := content.Array()
	blocks := make([]string, 0, len(list))

	for _, block := range list {
		if !advice(block) {
			blocks = append(blocks, block.Raw)
		}
	}

	return blocks, len(blocks) < len(list)
}

func advice(block gjson.Result) bool {
	switch block.Get("type").String() {
	case "server_tool_use":
		return block.Get("name").String() == "advisor"
	case advisorTool + "tool_result":
		return true
	default:
		return false
	}
}

// unfit reports whether Bedrock's runtime endpoint refuses the metadata of a
// request. It takes the field `metadata` of Anthropic's API for the request
// metadata it writes to the account's own logs, and allows few characters in
// that. Claude Code sends JSON in `metadata.user_id`, so every request of it
// is refused with "Request metadata contains a value that violates the
// regular expression".
//
// AWS documents the limits for Converse, and doesn't mention the field on
// the page of the Messages API. The refusal was seen on 2026-12-21.
// https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_Converse.html
func unfit(metadata gjson.Result) bool {
	if !metadata.Exists() {
		return false
	}

	if !metadata.IsObject() {
		return true
	}

	entries, refused := 0, false

	metadata.ForEach(func(key, value gjson.Result) bool {
		entries++
		refused = value.Type != gjson.String || key.String() == "" || !plainText(key.String()) || !plainText(value.String())

		return !refused
	})

	return refused || entries > maxMetadata
}

func plainText(text string) bool {
	return len(text) <= maxMetadataValue && !strings.ContainsFunc(text, func(char rune) bool {
		return (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') && !strings.ContainsRune(" \t\r\n\f\v:_@$#=/+,-.", char)
	})
}

// drop notes a part of the request that was left out, once.
func (run *run) drop(name string) {
	if !slices.Contains(run.event.Dropped, name) {
		run.event.Dropped = append(run.event.Dropped, name)
	}
}
