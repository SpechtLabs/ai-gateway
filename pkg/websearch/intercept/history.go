package intercept

import (
	"strings"

	"github.com/tidwall/gjson"
)

// convertHistory returns the messages as the model saw them, and whether
// that differs from what the client sent. Messages without a web search keep
// their bytes. With onlyOwn, the searches of a provider stay as well.
func convertHistory(messages gjson.Result, onlyOwn bool) (string, bool) {
	if !messages.IsArray() || !strings.Contains(messages.Raw, toolName) || (onlyOwn && !strings.Contains(messages.Raw, ownContent)) {
		return "", false
	}

	all := messages.Array()
	late := lateResults(all)
	converted := make([]string, 0, len(all)+2)
	changed := false

	// pending are results that belong at the start of the next message.
	var pending []string

	for _, message := range all {
		isUser := message.Get("role").String() == roleUser

		if len(pending) > 0 {
			if isUser {
				converted = append(converted, prepend(message, pending))
				pending = nil

				continue
			}

			converted = append(converted, messageOf(roleUser, pending))
			pending = nil
		}

		if isUser || !hasSearch(message.Get("content")) || (onlyOwn && !strings.Contains(message.Raw, ownContent)) {
			converted = append(converted, message.Raw)

			continue
		}

		var parts []string

		parts, pending = split(message.Get("content").Array(), late)
		converted = append(converted, parts...)
		changed = true
	}

	if !changed {
		return "", false
	}

	if len(pending) > 0 {
		converted = append(converted, messageOf(roleUser, pending))
	}

	return "[" + strings.Join(converted, ",") + "]", true
}

// lateResults finds the results whose call is in an earlier message, by the
// ID of the call. Anthropic puts a search off when the model asks for a tool
// of the client at the same time.
func lateResults(messages []gjson.Result) map[string]gjson.Result {
	late := map[string]gjson.Result{}

	for _, message := range messages {
		content := message.Get("content")
		if !content.IsArray() {
			continue
		}

		called := map[string]struct{}{}

		content.ForEach(func(_, block gjson.Result) bool {
			if isSearchUse(block) {
				called[block.Get("id").String()] = struct{}{}
			}

			if id := block.Get("tool_use_id").String(); isSearchResult(block) {
				if _, isOwn := called[id]; !isOwn {
					late[id] = block
				}
			}

			return true
		})
	}

	return late
}

func hasSearch(content gjson.Result) bool {
	found := false

	if content.IsArray() {
		content.ForEach(func(_, block gjson.Result) bool {
			found = isSearchUse(block) || isSearchResult(block)

			return !found
		})
	}

	return found
}

// split turns one answer of the assistant into the messages the model saw:
// its calls, our results, its next calls and so on. A run of result blocks
// ends a call of the model. The results of the last calls are returned on
// their own if nothing of the assistant follows them.
//
// The loop uses this function for what it sends, and Request for what the
// client sends back, so both give the same bytes.
func split(blocks []gjson.Result, late map[string]gjson.Result) (messages, pending []string) {
	var own []string

	answered := false
	results := resultsIn(blocks, late)

	for _, block := range blocks {
		if isSearchResult(block) {
			answered = true

			continue
		}

		if answered && len(pending) > 0 {
			messages = append(messages, messageOf(roleAssistant, own), messageOf(roleUser, pending))
			own, pending = nil, nil
		}

		answered = false

		if isSearchUse(block) {
			id := block.Get("id").String()
			own = append(own, toolUse(block))
			pending = append(pending, toolResult(id, results[id]))

			continue
		}

		if text := canonical(block); text != "" {
			own = append(own, text)
		}
	}

	if len(own) > 0 {
		messages = append(messages, messageOf(roleAssistant, own))
	}

	return messages, pending
}

// resultsIn finds the result of every call in an answer, by the ID of the
// call. One next to the call counts more than a late one, because some
// providers use an ID again in another answer.
func resultsIn(blocks []gjson.Result, late map[string]gjson.Result) map[string]gjson.Result {
	results := map[string]gjson.Result{}

	for _, block := range blocks {
		id := block.Get("id").String()

		switch {
		case isSearchResult(block):
			results[block.Get("tool_use_id").String()] = block
		case isSearchUse(block) && !results[id].Exists():
			results[id] = late[id]
		}
	}

	return results
}

func messageOf(role string, blocks []string) string {
	return `{"role":"` + role + `","content":[` + strings.Join(blocks, ",") + `]}`
}

// prepend puts results in front of what a user's message contains. All
// results of one answer have to be in one message, before anything else.
func prepend(message gjson.Result, results []string) string {
	content := message.Get("content")
	first := strings.Join(results, ",")

	var rest string

	switch {
	case content.IsArray():
		rest = strings.TrimLeft(content.Raw[1:], " \t\r\n")
	case content.Type == gjson.String && content.String() != "":
		rest = `{"type":"text","text":` + content.Raw + `}]`
	default:
		rest = "]"
	}

	if rest[0] != ']' {
		first += ","
	}

	start := content.Index - message.Index

	if !content.Exists() {
		return messageOf(roleUser, results)
	}

	return message.Raw[:start] + "[" + first + rest + message.Raw[start+len(content.Raw):]
}
