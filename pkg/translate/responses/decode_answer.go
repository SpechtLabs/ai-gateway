package responses

import (
	"fmt"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/openai"
)

// DecodeAnswer reads a complete answer of an OpenAI model.
func DecodeAnswer(body []byte, origins ir.Origins) (*ir.Answer, humane.Error) {
	if !scan.Valid(body) {
		return nil, humane.New("The provider's answer is not valid JSON.", "Try again.")
	}

	response := gjson.ParseBytes(body)
	if response.Get("status").String() == "failed" {
		return nil, humane.New(openai.DecodeError(body, 0).Text(), "Try again.")
	}

	if !response.Get("output").IsArray() {
		return nil, humane.New("The provider's answer has no output.", "Try again.")
	}

	answer := &ir.Answer{ID: response.Get("id").String(), Model: response.Get("model").String()}

	for _, item := range response.Get("output").Array() {
		blocks, problem := blocksOf(item, origins)
		if problem != nil {
			return nil, problem
		}

		answer.Blocks = append(answer.Blocks, blocks...)
	}

	outcome := &outcome{}
	for _, block := range answer.Blocks {
		outcome.see(block)
	}

	answer.Ending = outcome.ending(response)

	return answer, nil
}

// blocksOf reads a complete item.
func blocksOf(item gjson.Result, origins ir.Origins) ([]ir.Block, humane.Error) {
	switch kind := item.Get("type").String(); kind {
	case typeMessage:
		var blocks []ir.Block

		for _, part := range item.Get("content").Array() {
			block, problem := partOf(part)
			if problem != nil {
				return nil, problem
			}

			blocks = append(blocks, block)
		}

		return blocks, nil
	case typeReasoning:
		if !ir.Present(item.Get(fieldEncryptedContent)) {
			// Nothing in it could be used in a later request.
			return nil, nil
		}

		return []ir.Block{{Kind: ir.KindReasoning, Reasoning: &ir.Reasoning{OpenAI: item.Raw}}}, nil
	case typeFunctionCall, typeCustomCall:
		reader := newCall(item, origins)
		_, call := reader.finish(item)

		return []ir.Block{{Kind: ir.KindCall, Call: &call}}, nil
	default:
		return nil, ir.Unsupported(fmt.Sprintf("answers with items of type %q", kind))
	}
}

func partOf(part gjson.Result) (ir.Block, humane.Error) {
	switch kind := part.Get("type").String(); kind {
	case typeOutputText:
		return ir.Block{Kind: ir.KindText, Text: part.Get("text").String()}, nil
	case typeRefusal:
		return ir.Block{Kind: ir.KindRefusal, Text: part.Get("refusal").String()}, nil
	default:
		return ir.Block{}, ir.Unsupported(fmt.Sprintf("answers with content of type %q", kind))
	}
}

// outcome remembers what decides the stop reason. OpenAI only says that the
// answer is complete.
type outcome struct {
	called  bool
	refusal string
}

func (outcome *outcome) see(block ir.Block) {
	switch block.Kind {
	case ir.KindCall:
		outcome.called = true
	case ir.KindRefusal:
		outcome.refusal += block.Text
	case ir.KindText, ir.KindImage, ir.KindDocument, ir.KindResult, ir.KindReasoning, ir.KindSearch:
	}
}

func (outcome *outcome) ending(response gjson.Result) ir.Ending {
	usage := response.Get("usage")
	ending := ir.Ending{Stop: ir.StopEnd, Explanation: outcome.refusal, Usage: ir.FromTotal(
		usage.Get("input_tokens").Int(), usage.Get("input_tokens_details.cached_tokens").Int(),
		usage.Get("input_tokens_details.cache_write_tokens").Int(), usage.Get("output_tokens").Int(),
		usage.Get("output_tokens_details.reasoning_tokens").Int(),
	)}

	switch {
	case response.Get("status").String() == "incomplete":
		ending.Stop = ir.StopLimit
		if response.Get("incomplete_details.reason").String() == "content_filter" {
			ending.Stop = ir.StopRefusal
		}
	case outcome.refusal != "":
		ending.Stop = ir.StopRefusal
	case outcome.called:
		ending.Stop = ir.StopTool
	}

	return ending
}
