package intercept

import (
	"bytes"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

const (
	// toolName is the only name Anthropic's tool can have.
	toolName = "web_search"

	// toolPrefix starts every version of the tool's type.
	toolPrefix = "web_search_"

	// description and schema are what the model sees. Changing either one
	// breaks the prompt caches and the signed reasoning of running sessions.
	description = "Searches the web and returns the most relevant passages of the pages it finds, each with title, address and date. " +
		"Use it for anything that is recent, that changes, or that you are not sure about. " +
		"Write a short query of at most 200 characters. When you use a result, name the page and its address in your answer."
	schema = `{"type":"object","properties":{"query":{"type":"string","description":"What to search for, at most 200 characters."}},"required":["query"]}`
)

// Location is where the user is, as far as the client says.
type Location struct {
	// City is a name, such as `Berlin`.
	City string

	// Region is a state or a region.
	Region string

	// Country is a code of two letters.
	Country string

	// Timezone is a name of the IANA database.
	Timezone string
}

// Settings are what the client's definition of the tool asks for.
type Settings struct {
	// MaxUses bounds the searches of one turn. Zero means that the client
	// set no limit.
	MaxUses int

	// Used counts the searches that earlier requests of the same turn made.
	// They count against MaxUses.
	Used int

	// AllowedDomains are the only ones results may come from, if set.
	AllowedDomains []string

	// BlockedDomains are never in the results.
	BlockedDomains []string

	// UserLocation is the zero value if the client doesn't say.
	UserLocation Location

	// MaxResults is how many pages the client wants for one search. Zero
	// leaves it to the Interceptor.
	MaxResults int

	// Sources is set when the client wants the addresses that a search
	// found, which the Responses format leaves out by default.
	Sources bool
}

// Prepare returns the body as the upstream understands it, and the settings
// for Run. The body is in the client's format: Messages or Responses. An
// upstream that searches itself keeps the tool, and only gets the results of
// the gateway's earlier searches as text.
//
// The result depends on nothing but the arguments, so the same conversation
// gives the same bytes on every turn.
func Prepare(format protocol.Format, body []byte, native bool) ([]byte, Settings, humane.Error) {
	switch {
	case format == protocol.FormatResponses:
		return prepareResponses(body, native)
	case native:
		return ownHistory(body)
	default:
		return Request(body)
	}
}

// ownHistory replaces the gateway's earlier searches in a request in the
// Messages format, and nothing else.
func ownHistory(body []byte) ([]byte, Settings, humane.Error) {
	if !bytes.Contains(body, []byte(ownContent)) {
		return body, Settings{}, nil
	}

	object, parseErr := scan.Parse(body)
	if parseErr != nil {
		return nil, Settings{}, parseErr
	}

	converted, isChanged := convertHistory(object.Get("messages"), true)
	if !isChanged {
		return body, Settings{}, nil
	}

	return object.Edit(scan.Change{Name: "messages", Raw: converted}), Settings{}, nil
}

// Request returns a body in the Messages format as a model without a web
// search of its own understands it, and the settings for Run. Without a web search in the
// tools or the conversation it returns the same slice.
//
// The result depends on nothing but the body, so the same conversation gives
// the same bytes on every turn.
func Request(body []byte) ([]byte, Settings, humane.Error) {
	if !bytes.Contains(body, []byte(toolName)) {
		return body, Settings{}, nil
	}

	object, parseErr := scan.Parse(body)
	if parseErr != nil {
		return nil, Settings{}, parseErr
	}

	tools, settings, toolsErr := replaceTools(object.Get("tools"))
	if toolsErr != nil {
		return nil, Settings{}, toolsErr
	}

	messages := object.Get("messages")
	settings.Used = usedInTurn(messages)

	var changes []scan.Change
	if tools != "" {
		changes = append(changes, scan.Change{Name: "tools", Raw: tools})
	}

	if converted, isChanged := convertHistory(messages, false); isChanged {
		changes = append(changes, scan.Change{Name: "messages", Raw: converted})
	}

	if len(changes) == 0 {
		return body, settings, nil
	}

	return object.Edit(changes...), settings, nil
}

// isSearchTool reports whether a tool is Anthropic's web search.
func isSearchTool(tool gjson.Result) bool {
	return strings.HasPrefix(tool.Get("type").String(), toolPrefix)
}

// replaceTools returns the list of tools with an ordinary tool in place of
// Anthropic's, or nothing if there is none.
func replaceTools(tools gjson.Result) (string, Settings, humane.Error) {
	var (
		settings Settings
		problem  humane.Error
		edited   strings.Builder
	)

	if !tools.IsArray() {
		return "", settings, nil
	}

	position := 0

	tools.ForEach(func(_, tool gjson.Result) bool {
		if !isSearchTool(tool) {
			return true
		}

		if settings, problem = readSettings(tool); problem != nil {
			return false
		}

		start := tool.Index - tools.Index
		edited.WriteString(tools.Raw[position:start])
		edited.WriteString(ordinaryTool(tool, settings))
		position = start + len(tool.Raw)

		return true
	})

	if problem != nil || position == 0 {
		return "", settings, problem
	}

	edited.WriteString(tools.Raw[position:])

	return edited.String(), settings, nil
}

// describeTool returns the description the model gets. What the client set
// about the place and the domains goes into it, so that the model can write
// better queries.
func describeTool(settings Settings) string {
	text := description

	var place []string

	for _, part := range []string{settings.UserLocation.City, settings.UserLocation.Region, settings.UserLocation.Country} {
		if part != "" {
			place = append(place, part)
		}
	}

	if len(place) > 0 {
		text += " The user is in " + strings.Join(place, ", ") + "."
	}

	if settings.UserLocation.Timezone != "" {
		text += " The user's time zone is " + settings.UserLocation.Timezone + "."
	}

	if len(settings.AllowedDomains) > 0 {
		text += " It only returns pages of: " + strings.Join(settings.AllowedDomains, ", ") + "."
	}

	return text
}

// ordinaryTool returns the definition the model gets.
func ordinaryTool(tool gjson.Result, settings Settings) string {
	text := describeTool(settings)

	writer := wire.NewWriter(len(text) + len(schema) + 128)
	writer.Object()
	writer.Text("name", toolName)
	writer.Text("description", text)
	writer.RawField("input_schema", schema)

	for _, kept := range []string{"cache_control", "defer_loading"} {
		if value := tool.Get(kept); value.Exists() {
			writer.RawField(kept, value.Raw)
		}
	}

	writer.EndObject()

	return string(writer.Bytes())
}

// readSettings checks the definition the way Anthropic does.
func readSettings(tool gjson.Result) (Settings, humane.Error) {
	settings := Settings{
		AllowedDomains: texts(tool.Get("allowed_domains")),
		BlockedDomains: texts(tool.Get("blocked_domains")),
	}

	if problem := settings.checkDomains(); problem != nil {
		return Settings{}, problem
	}

	if limit := tool.Get("max_uses"); limit.Exists() && limit.Type != gjson.Null {
		if limit.Type != gjson.Number || limit.Int() < 1 || limit.Float() != float64(limit.Int()) {
			return Settings{}, humane.New("`max_uses` of the web search tool is not a positive number.", "Set it to 1 or more, or leave it out.")
		}

		settings.MaxUses = int(limit.Int())
	}

	settings.UserLocation = locationOf(tool.Get("user_location"))

	return settings, nil
}

func (settings Settings) checkDomains() humane.Error {
	if len(settings.AllowedDomains) > 0 && len(settings.BlockedDomains) > 0 {
		return humane.New("The web search tool has both `allowed_domains` and `blocked_domains`.", "Use only one of them.")
	}

	for _, domain := range slices.Concat(settings.AllowedDomains, settings.BlockedDomains) {
		if !validDomain(domain) {
			return humane.New("The web search tool has a domain that is not valid.",
				"Write domains without `https://`, such as `example.com` or `example.com/blog`. `*` is only allowed in the path.")
		}
	}

	return nil
}

// locationOf reads the place, which looks the same in both formats.
func locationOf(place gjson.Result) Location {
	return Location{
		City: place.Get("city").String(), Region: place.Get("region").String(),
		Country: place.Get("country").String(), Timezone: place.Get("timezone").String(),
	}
}

func texts(list gjson.Result) []string {
	var found []string

	if list.IsArray() {
		for _, entry := range list.Array() {
			found = append(found, entry.String())
		}
	}

	return found
}

// usedInTurn counts the searches of the turn that the last message goes on
// with. Anthropic counts a turn the same way: it goes on as long as the user
// only sends results of tools.
func usedInTurn(messages gjson.Result) int {
	all := messages.Array()
	used := 0

	for _, message := range slices.Backward(all) {
		content := message.Get("content")

		if message.Get("role").String() != roleAssistant {
			if !onlyToolResults(content) {
				break
			}

			continue
		}

		content.ForEach(func(_, block gjson.Result) bool {
			if isSearchUse(block) {
				used++
			}

			return true
		})
	}

	return used
}

func onlyToolResults(content gjson.Result) bool {
	if !content.IsArray() {
		return false
	}

	blocks := content.Array()
	for _, block := range blocks {
		if block.Get("type").String() != typeToolResult {
			return false
		}
	}

	return len(blocks) > 0
}
