package mockprovider

import (
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"
)

const (
	// quotedRunes is how much of a tool's result an answer repeats.
	quotedRunes = 1000

	// argumentRunes is the size of the pieces of a tool's input.
	argumentRunes = 32

	// thinking is the reasoning of every answer that has one.
	thinking = "The user wants an answer. I will give one."

	// compacted is the hidden content of every compaction.
	compacted = "The mock compacted this conversation."
)

type blockKind string

const (
	blockReasoning  blockKind = "reasoning"
	blockText       blockKind = "text"
	blockCall       blockKind = "call"
	blockSearch     blockKind = "search"
	blockCompaction blockKind = "compaction"
)

// block is one part of an answer in no particular format.
type block struct {
	kind blockKind

	// text is the text, the input of a call, or the query of a search that
	// the provider ran itself.
	text string

	// tool is the tool to call.
	tool tool

	// pieces are the text as it is streamed.
	pieces []string
}

type reply struct {
	blocks []block

	// declined is set when the model refuses to answer, the way Claude
	// does: without an error, and without content.
	declined bool
}

// tokens is the output. Every piece counts the same.
func (reply reply) tokens() int {
	pieces := 0
	for _, block := range reply.blocks {
		pieces += len(block.pieces)
	}

	return pieces * TokensPerChunk
}

func (reply reply) has(kind blockKind) bool {
	for _, block := range reply.blocks {
		if block.kind == kind {
			return true
		}
	}

	return false
}

// plan decides what to answer. A model that is told to decline says
// nothing else.
func (exchange *exchange) plan(conversation conversation) reply {
	commands := parseScript(conversation.prompt)
	if commands.declines(exchange.body.Get("model").String()) {
		return reply{declined: true}
	}

	return exchange.planned(conversation, commands)
}

func (exchange *exchange) planned(conversation conversation, commands script) reply {
	exchange.behavior = exchange.behavior.adjust(commands)

	first := len(conversation.results) == 0
	if conversation.compact || (commands.compact && first && exchange.body.Get("input").Exists()) {
		return reply{blocks: []block{{kind: blockCompaction, text: compacted, pieces: []string{compacted}}}}
	}

	var blocks []block
	if thinks(exchange.body) {
		blocks = append(blocks, block{kind: blockReasoning, text: thinking, pieces: words(thinking)})
	}

	tools := toolsOf(exchange.body)

	searcher, canSearch := find(tools, webSearch)
	if !canSearch {
		searcher, canSearch = find(tools, gatewaySearch)
	}

	if !canSearch {
		commands.search = ""
	}

	if first {
		if calls := exchange.calls(commands, tools, searcher); len(calls) > 0 {
			return reply{blocks: append(blocks, calls...)}
		}
	}

	if commands.search != "" && searcher.hosted {
		blocks = append(blocks, block{kind: blockSearch, text: commands.search, pieces: []string{commands.search}})
	}

	pieces := generated(exchange.behavior.Chunks)

	switch {
	case commands.say != nil:
		pieces = words(*commands.say)
	case commands.search != "" && searcher.hosted:
		pieces = words(quote("The search found: ", findPages(commands.search, defaultResults)[0].Text))
	case !first && (len(commands.tools) > 0 || commands.search != ""):
		pieces = words(quote("The tool returned: ", strings.Join(conversation.results, "\n")))
	}

	return reply{blocks: append(blocks, block{kind: blockText, text: strings.Join(pieces, ""), pieces: pieces})}
}

// calls returns the calls that the client has to carry out.
func (exchange *exchange) calls(commands script, tools []tool, searcher tool) []block {
	calls := make([]block, 0, len(commands.tools)+1)

	for _, command := range commands.tools {
		wanted, _ := find(tools, command.name)
		calls = append(calls, exchange.call(wanted, command.input))
	}

	if commands.search != "" && !searcher.hosted {
		query, _ := json.Marshal(map[string]string{"query": commands.search})
		calls = append(calls, exchange.call(searcher, query))
	}

	return calls
}

// call prepares a tool call. The parameters that the tool's schema marks are
// encrypted.
func (exchange *exchange) call(wanted tool, input json.RawMessage) block {
	value := gjson.ParseBytes(input)
	text := value.Raw

	switch {
	case wanted.custom:
		text = value.String()
		wanted.encrypted = nil
	case !value.IsObject():
		wrapped, _ := json.Marshal(map[string]json.RawMessage{"input": input})
		text = string(wrapped)
	case len(wanted.encrypted) > 0:
		text, wanted.encrypted = exchange.encrypt(input, wanted.encrypted)
	}

	return block{kind: blockCall, text: text, tool: wanted, pieces: split(text, argumentRunes)}
}

// encrypt returns the arguments with the marked ones encrypted, and the names
// of those that are there.
func (exchange *exchange) encrypt(input json.RawMessage, marked []string) (string, []string) {
	var arguments map[string]any

	_ = json.Unmarshal(input, &arguments)

	var names []string

	for _, name := range marked {
		if text, isText := arguments[name].(string); isText {
			arguments[name] = exchange.provider.vault.hide(contentPrefix, text)
			names = append(names, name)
		}
	}

	encoded, _ := json.Marshal(arguments)

	return string(encoded), names
}

// thinks reports whether the request asks for reasoning, in any format.
func thinks(body gjson.Result) bool {
	switch body.Get("thinking.type").String() {
	case "enabled", "adaptive":
		return true
	}

	return body.Get("reasoning").IsObject() || body.Get("reasoning_effort").Exists() || includesEncrypted(body)
}

// generated is the usual answer.
func generated(count int) []string {
	sentence := []string{"This ", "answer ", "comes ", "from ", "the ", "mock ", "provider, ", "not ", "from ", "a ", "model. "}
	pieces := make([]string, count)

	for index := range pieces {
		pieces[index] = sentence[index%len(sentence)]
	}

	return pieces
}

func words(text string) []string { return strings.SplitAfter(text, " ") }

func quote(intro, text string) string {
	return intro + split(text, quotedRunes)[0]
}

// split cuts a text into pieces of at most this many characters.
func split(text string, size int) []string {
	runes := []rune(text)

	var pieces []string
	for len(runes) > size {
		pieces = append(pieces, string(runes[:size]))
		runes = runes[size:]
	}

	return append(pieces, string(runes))
}
