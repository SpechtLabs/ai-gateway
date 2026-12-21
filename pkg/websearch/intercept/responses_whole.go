package intercept

import (
	"context"
	"io"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

// responsesWhole puts the answers of all calls into one response.
func (loop *loop) responsesWhole(ctx context.Context) humane.Error {
	var (
		output []string
		id     string
	)

	body := loop.turn.First

	for isFirst := true; ; isFirst = false {
		answer, readErr := readWhole(ctx, body)
		if readErr != nil {
			return readErr
		}

		response := gjson.ParseBytes(answer)
		current := responsesRound(response)

		if isFirst {
			id = response.Get("id").String()

			if len(current.searches) == 0 {
				_, writeErr := loop.output.Write(answer)

				return plain(writeErr)
			}
		}

		if len(current.searches) > 0 {
			loop.addResults(&current, loop.lookup(ctx, &current))
		}

		output = append(output, current.blocks...)

		if !loop.goesOn(&current) {
			_, writeErr := loop.output.Write([]byte(loop.mergeResponse(response, id, output)))

			return plain(writeErr)
		}

		loop.total.add(current.usage)

		following, callErr := loop.nextResponse(ctx, &current)
		if callErr != nil {
			return callErr
		}

		body = following
	}
}

// responsesRound reads a complete response.
func responsesRound(response gjson.Result) round {
	current := round{stop: stopOf(response), usage: counts{}}
	current.usage.take(response.Get("usage"))

	for _, item := range response.Get("output").Array() {
		if isSearchFunction(item) {
			current.ask(search{id: item.Get("call_id").String(), input: item.Get("arguments").String()})

			continue
		}

		current.clientTools = current.clientTools || forClient(item)
		current.blocks = append(current.blocks, item.Raw)
	}

	return current
}

// stopOf returns why the model stopped, in the words of the Messages format.
// Only a complete answer can have calls that are complete.
func stopOf(response gjson.Result) string {
	if response.Get("status").String() == statusCompleted {
		return stopToolUse
	}

	return stopEndTurn
}

// ask remembers a search, and the place its item has in the answer.
func (round *round) ask(asked search) {
	round.places = append(round.places, len(round.blocks))
	round.searches = append(round.searches, asked)
	round.blocks = append(round.blocks, searchItem(asked, statusCompleted, nil))
}

// addResults completes the items of the searches, and adds the one with what
// they found.
func (loop *loop) addResults(current *round, findings []finding) {
	for index, asked := range current.searches {
		current.blocks[current.places[index]] = loop.foundItem(asked, findings[index])
	}

	current.blocks = append(current.blocks, roundItem(current.searches, findings))
}

func (loop *loop) foundItem(asked search, found finding) string {
	if found.code != "" {
		return searchItem(asked, statusFailed, nil)
	}

	if !loop.turn.Settings.Sources {
		return searchItem(asked, statusCompleted, nil)
	}

	addresses := make([]string, 0, len(found.pages))
	for _, page := range found.pages {
		addresses = append(addresses, clean(page).URL)
	}

	return searchItem(asked, statusCompleted, addresses)
}

// mergeResponse returns the last response with the items of all.
func (loop *loop) mergeResponse(last gjson.Result, id string, output []string) string {
	changes := []scan.Change{scan.Text("id", id)}

	if usage := last.Get("usage"); usage.IsObject() {
		changes = append(changes, scan.Change{Name: "usage", Raw: usageOf(usage, loop.lastUsage(usage), 0)})
	}

	if output != nil {
		changes = append(changes, scan.Change{Name: "output", Raw: "[" + strings.Join(output, ",") + "]"})
	}

	return edit(last, changes...)
}

// lastUsage returns the numbers of the last call, with everything the model
// wrote in this turn. The input isn't added up: the last call's has the
// earlier ones in it. Codex takes the number for the size of its
// conversation, and would compact that much too early.
func (loop *loop) lastUsage(usage gjson.Result) counts {
	written, reasoned := loop.total["output_tokens"], loop.total["output_tokens_details.reasoning_tokens"]
	numbers := counts{
		"output_tokens": usage.Get("output_tokens").Int() + written,
		"total_tokens":  usage.Get("total_tokens").Int() + written,
	}

	if reasoned > 0 {
		numbers["output_tokens_details.reasoning_tokens"] = usage.Get("output_tokens_details.reasoning_tokens").Int() + reasoned
	}

	return numbers
}

// nextResponse calls the model again, with its own answer and the results.
func (loop *loop) nextResponse(ctx context.Context, current *round) (io.ReadCloser, humane.Error) {
	object, parseErr := scan.Parse(loop.body)
	if parseErr != nil {
		return nil, humane.Wrap(parseErr, "The request can't be continued after a web search.", "Report this as a bug.")
	}

	var items []string

	switch input := object.Get("input"); {
	case input.IsArray():
		for _, item := range input.Array() {
			items = append(items, item.Raw)
		}
	case input.Type == gjson.String:
		items = append(items, `{"type":"message","role":"user","content":`+input.Raw+`}`)
	}

	var answer []string

	for _, block := range current.blocks {
		item := gjson.Parse(block)
		if _, isRound := roundIn(item); isRound || item.Get("type").String() == typeSearchItem {
			answer = append(answer, block)
		} else if text := sendable(item); text != "" {
			answer = append(answer, text)
		}
	}

	converted, _ := convertItems(gjson.Parse("["+strings.Join(answer, ",")+"]"), false)
	for _, item := range gjson.Parse(converted).Array() {
		items = append(items, item.Raw)
	}

	changes := []scan.Change{{Name: "input", Raw: "[" + strings.Join(items, ",") + "]"}}
	if choice := loop.responsesChoice(object.Get("tool_choice")); choice != "" {
		changes = append(changes, scan.Change{Name: "tool_choice", Raw: choice})
	}

	loop.body = object.Edit(changes...)

	following, callErr := loop.turn.Call(ctx, loop.body)
	if callErr != nil {
		return nil, humane.Wrap(callErr, "The model could not go on after a web search.", "Try again.")
	}

	return following, nil
}

// responsesChoice does what toolChoice does.
func (loop *loop) responsesChoice(choice gjson.Result) string {
	switch {
	case loop.refused >= maxRefused:
		loop.final = true

		return `"none"`
	case choice.Get("type").String() == "allowed_tools":
		return edit(choice, scan.Text("mode", "auto"))
	case choice.IsObject(), choice.String() == "required":
		return `"auto"`
	default:
		return ""
	}
}
