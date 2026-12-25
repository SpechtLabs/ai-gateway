package mockprovider

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// script is what a prompt tells the mock to do. Commands can stand anywhere
// in the text:
//
//	[[tool:NAME {"a":1}]]  call this tool, several are called at once
//	[[tool:NAME "text"]]   the same for a tool with free text as its input
//	[[search:QUERY]]       call the web search, if there is one
//	[[say:TEXT]]           answer exactly this, after the results of any tools
//	[[compact]]            answer with a compaction, in Responses only
//	[[chunks:N]]           send N pieces of the usual answer
//	[[slow:500ms]]         wait this long between pieces
//	[[refuse:WORD]]        decline, if the model's name contains the word
type script struct {
	refuse  string
	tools   []toolCommand
	search  string
	say     *string
	compact bool
	chunks  int
	slow    time.Duration
}

type toolCommand struct {
	name  string
	input json.RawMessage
}

// parseScript reads the commands. It ignores what it doesn't understand, so
// that ordinary text with brackets is not a problem.
func parseScript(text string) script {
	var parsed script

	for {
		_, after, found := strings.Cut(text, "[[")
		if !found {
			return parsed
		}

		text = after

		if rest, isTool := strings.CutPrefix(after, "tool:"); isTool {
			text = parsed.addTool(rest)

			continue
		}

		command, rest, closed := strings.Cut(after, "]]")
		if closed && parsed.add(command) {
			text = rest
		}
	}
}

// addTool reads a tool call and returns the text after it. The input can
// contain brackets and even other commands.
func (script *script) addTool(text string) string {
	name, rest, _ := strings.Cut(text, " ")
	if end := strings.Index(text, "]]"); end >= 0 && end < len(name) {
		script.tools = append(script.tools, toolCommand{name: text[:end], input: json.RawMessage("{}")})

		return text[end+2:]
	}

	var input json.RawMessage

	decoder := json.NewDecoder(strings.NewReader(rest))
	if decodeErr := decoder.Decode(&input); decodeErr != nil {
		return text
	}

	after, closed := strings.CutPrefix(strings.TrimLeft(rest[decoder.InputOffset():], " "), "]]")
	if !closed {
		return text
	}

	script.tools = append(script.tools, toolCommand{name: name, input: input})

	return after
}

// declines reports whether the prompt tells this model to refuse.
func (script script) declines(model string) bool {
	return script.refuse != "" && strings.Contains(model, script.refuse)
}

func (script *script) add(command string) bool {
	name, value, _ := strings.Cut(command, ":")

	switch name {
	case "say":
		script.say = &value
	case "search":
		script.search = strings.TrimSpace(value)
	case "compact":
		script.compact = true
	case "refuse":
		script.refuse = strings.TrimSpace(value)

		return script.refuse != ""
	case "chunks":
		count, countErr := strconv.Atoi(value)
		script.chunks = max(0, count)

		return countErr == nil
	case "slow":
		pause, pauseErr := time.ParseDuration(value)
		script.slow = pause

		return pauseErr == nil
	default:
		return false
	}

	return true
}
