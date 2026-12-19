package intercept

import (
	"context"
	"io"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

// maxWhole bounds an answer that is not a stream.
const maxWhole = 64 << 20

// whole puts the answers of all calls into one message.
func (loop *loop) whole(ctx context.Context) humane.Error {
	var (
		content []string
		id      string
	)

	body := loop.turn.First

	for isFirst := true; ; isFirst = false {
		answer, readErr := readWhole(ctx, body)
		if readErr != nil {
			return readErr
		}

		message := gjson.ParseBytes(answer)
		current := roundOf(message)

		if isFirst {
			id = message.Get("id").String()

			if len(current.searches) == 0 {
				_, writeErr := loop.output.Write(answer)

				return plain(writeErr)
			}
		}

		loop.search(ctx, &current)
		loop.total.add(current.usage)
		content = append(content, current.blocks...)

		if !loop.goesOn(&current) {
			_, writeErr := loop.output.Write([]byte(loop.merge(message, id, content, &current)))

			return plain(writeErr)
		}

		following, callErr := loop.next(ctx, &current)
		if callErr != nil {
			return callErr
		}

		body = following
	}
}

// merge returns the last message with the blocks and the tokens of all.
func (loop *loop) merge(last gjson.Result, id string, content []string, current *round) string {
	changes := []scan.Change{
		scan.Text("id", id),
		{Name: "content", Raw: "[" + strings.Join(content, ",") + "]"},
		{Name: "usage", Raw: usageOf(last.Get("usage"), loop.total, loop.answer.Searches())},
	}

	if len(current.searches) > 0 && current.stop == stopToolUse && !current.clientTools {
		changes = append(changes, scan.Text("stop_reason", stopEndTurn))
	}

	return edit(last, changes...)
}

func readWhole(ctx context.Context, body io.ReadCloser) ([]byte, humane.Error) {
	defer guard(ctx, body)()

	answer, readErr := io.ReadAll(io.LimitReader(body, maxWhole+1))
	if readErr != nil {
		return nil, humane.Wrap(readErr, "The upstream's answer broke off.", "Check the provider's status page.")
	}

	if len(answer) > maxWhole || !scan.Valid(answer) {
		return nil, humane.New("The upstream's answer is too large or not valid JSON.", "Check the provider's status page.")
	}

	return answer, nil
}

// roundOf reads a complete message.
func roundOf(message gjson.Result) round {
	current := round{stop: message.Get("stop_reason").String(), usage: counts{}}
	current.usage.take(message.Get("usage"))

	for _, block := range message.Get("content").Array() {
		if isSearchCall(block) {
			current.add(search{id: block.Get("id").String(), input: block.Get("input").Raw})

			continue
		}

		current.clientTools = current.clientTools || block.Get("type").String() == typeToolUse
		current.blocks = append(current.blocks, block.Raw)
	}

	return current
}
