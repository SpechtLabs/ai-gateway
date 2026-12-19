package anthropic

import (
	"fmt"
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

// DecodeAnswer reads a complete answer of Claude.
func DecodeAnswer(body []byte, origins ir.Origins) (*ir.Answer, humane.Error) {
	if !scan.Valid(body) {
		return nil, humane.New("The provider's answer is not valid JSON.", "Try again.")
	}

	message := gjson.ParseBytes(body)
	if !message.Get("content").IsArray() {
		return nil, humane.New("The provider's answer has no content.", "Try again.")
	}

	answer := &ir.Answer{ID: message.Get("id").String(), Model: message.Get("model").String()}
	searches := &searches{}

	for _, raw := range message.Get("content").Array() {
		if searches.take(raw) {
			if block, complete := searches.complete(); complete {
				answer.Blocks = append(answer.Blocks, block)
			}

			continue
		}

		answer.Blocks = append(answer.Blocks, searches.flush()...)

		block, problem := blockOf(raw, origins)
		if problem != nil {
			return nil, problem
		}

		answer.Blocks = append(answer.Blocks, block)
	}

	answer.Blocks = append(answer.Blocks, searches.flush()...)
	answer.Ending = endingOf(message)
	takeUsage(&answer.Ending.Usage, message.Get("usage"))

	return answer, nil
}

// blockOf reads a complete block of an answer.
func blockOf(raw gjson.Result, origins ir.Origins) (ir.Block, humane.Error) {
	switch kind := raw.Get("type").String(); kind {
	case typeText:
		return ir.Block{Kind: ir.KindText, Text: raw.Get("text").String(), Citations: citationsOf(raw.Get("citations"))}, nil
	case typeThinking, typeRedactedThinking:
		return reasoningOf(raw), nil
	case typeToolUse:
		reader := ir.NewCallReader(origins.Call(raw.Get("id").String(), raw.Get("name").String()))
		reader.Write(raw.Get("input").Raw)
		_, call := reader.Finish()

		return ir.Block{Kind: ir.KindCall, Call: &call}, nil
	default:
		return ir.Block{}, unsupportedAnswer(kind)
	}
}

func unsupportedAnswer(kind string) humane.Error {
	return ir.Unsupported(fmt.Sprintf("answers with content of type %q", kind))
}

// reasoningOf keeps the block exactly as it is, because Claude checks its
// signature when it comes back.
func reasoningOf(raw gjson.Result) ir.Block {
	reasoning := &ir.Reasoning{Claude: raw.Raw}
	if text := raw.Get("thinking").String(); text != "" {
		reasoning.Summary = []string{text}
	}

	return ir.Block{Kind: ir.KindReasoning, Reasoning: reasoning}
}

func citationsOf(list gjson.Result) []ir.Citation {
	var citations []ir.Citation

	for _, citation := range list.Array() {
		if citation.Get("type").String() == "web_search_result_location" {
			citations = append(citations, ir.Citation{URL: citation.Get("url").String(), Title: citation.Get("title").String()})
		}
	}

	return citations
}

// searches collects the blocks of web searches. Claude wants the search and
// its result back together, so they travel in one envelope.
type searches struct {
	blocks  []string
	queries []string
	running int
}

// take keeps a block that belongs to a search.
func (searches *searches) take(raw gjson.Result) bool {
	switch raw.Get("type").String() {
	case typeServerToolUse:
		if raw.Get("name").String() != webSearch {
			return false
		}

		searches.running++
		searches.queries = append(searches.queries, raw.Get("input.query").String())
	case typeSearchResult:
		searches.running--
	default:
		return false
	}

	searches.blocks = append(searches.blocks, raw.Raw)

	return true
}

// complete returns the collected blocks once every search has its result.
func (searches *searches) complete() (ir.Block, bool) {
	if len(searches.blocks) == 0 || searches.running > 0 {
		return ir.Block{}, false
	}

	block := ir.Block{Kind: ir.KindSearch, Reasoning: &ir.Reasoning{
		Claude: "[" + strings.Join(searches.blocks, ",") + "]", Query: strings.Join(searches.queries, "; "),
	}}
	searches.blocks, searches.queries, searches.running = nil, nil, 0

	return block, true
}

// flush returns what is left, such as a search that Claude continues in the
// next request.
func (searches *searches) flush() []ir.Block {
	searches.running = 0

	block, collected := searches.complete()
	if !collected {
		return nil
	}

	return []ir.Block{block}
}

// endingOf reads the stop reason of a message or of a message_delta.
func endingOf(message gjson.Result) ir.Ending {
	stops := map[string]ir.Stop{
		"end_turn": ir.StopEnd, "max_tokens": ir.StopLimit, "stop_sequence": ir.StopSequence, typeToolUse: ir.StopTool,
		"pause_turn": ir.StopPause, "refusal": ir.StopRefusal, "model_context_window_exceeded": ir.StopContext,
	}

	stop, known := stops[message.Get("stop_reason").String()]
	if !known {
		stop = ir.StopEnd
	}

	return ir.Ending{
		Stop: stop, Sequence: message.Get("stop_sequence").String(),
		Explanation: message.Get("stop_details.explanation").String(),
	}
}

// takeUsage overwrites the counts that are present. They are totals.
func takeUsage(usage *ir.Usage, reported gjson.Result) {
	for path, target := range map[string]*int64{
		"input_tokens": &usage.Input, "output_tokens": &usage.Output,
		"cache_read_input_tokens": &usage.CacheRead, "cache_creation_input_tokens": &usage.CacheWrite,
		"output_tokens_details.thinking_tokens": &usage.Reasoning,
	} {
		if count := reported.Get(path); count.Type == gjson.Number {
			*target = count.Int()
		}
	}
}
