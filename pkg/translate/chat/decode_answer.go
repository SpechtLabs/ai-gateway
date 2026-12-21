package chat

import (
	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

// DecodeAnswer reads a complete Chat Completions answer. Most models that
// reason add their reasoning in a field that OpenAI's format doesn't have.
// They work worse, or refuse the request, if it doesn't come back with the
// next one: https://api-docs.deepseek.com/guides/thinking_mode/
func DecodeAnswer(body []byte, origins ir.Origins) (*ir.Answer, humane.Error) {
	if !scan.Valid(body) {
		return nil, humane.New("The provider's answer is not valid JSON.", "Try again.")
	}

	completion := gjson.ParseBytes(body)

	choice := completion.Get("choices.0")
	if !choice.Get("message").IsObject() {
		return nil, humane.New("The provider's answer has no message.", "Try again.")
	}

	answer := &ir.Answer{ID: completion.Get("id").String(), Model: completion.Get("model").String()}
	outcome := outcome{reason: choice.Get("finish_reason").String()}
	message := choice.Get("message")

	if field, text := reasoningOf(message); text != "" {
		answer.Blocks = append(answer.Blocks, reasoningBlock(field, text))
	}

	if text := message.Get("content").String(); text != "" {
		answer.Blocks = append(answer.Blocks, ir.Block{Kind: ir.KindText, Text: text})
	}

	if refusal := message.Get("refusal").String(); refusal != "" {
		outcome.refusal = refusal
		answer.Blocks = append(answer.Blocks, ir.Block{Kind: ir.KindRefusal, Text: refusal})
	}

	for _, entry := range message.Get("tool_calls").Array() {
		reader := ir.NewCallReader(origins.Call(entry.Get("id").String(), entry.Get("function.name").String()))
		reader.Write(entry.Get("function.arguments").String())
		_, call := reader.Finish()

		outcome.called = true
		answer.Blocks = append(answer.Blocks, ir.Block{Kind: ir.KindCall, Call: &call})
	}

	answer.Ending = outcome.ending(usageOf(completion.Get("usage")))

	return answer, nil
}

// reasoningOf returns the reasoning of a message or a piece of it. Providers
// that fill both fields repeat the same text.
func reasoningOf(message gjson.Result) (field, text string) {
	for _, field := range ir.ReasoningFields() {
		if value := message.Get(field); value.Type == gjson.String && value.Str != "" {
			return field, value.Str
		}
	}

	return "", ""
}

func reasoningBlock(field, text string) ir.Block {
	return ir.Block{Kind: ir.KindReasoning, Reasoning: &ir.Reasoning{Chat: field, Summary: []string{text}}}
}

func usageOf(usage gjson.Result) ir.Usage {
	return ir.FromTotal(
		usage.Get("prompt_tokens").Int(), usage.Get("prompt_tokens_details.cached_tokens").Int(),
		usage.Get("prompt_tokens_details.cache_write_tokens").Int(), usage.Get("completion_tokens").Int(),
		usage.Get("completion_tokens_details.reasoning_tokens").Int(),
	)
}

// outcome remembers what decides the stop reason. Some providers report
// `stop` although the model called a tool.
type outcome struct {
	reason  string
	refusal string
	called  bool
}

func (outcome outcome) ending(usage ir.Usage) ir.Ending {
	ending := ir.Ending{Stop: ir.StopEnd, Explanation: outcome.refusal, Usage: usage}

	switch {
	case outcome.reason == "length":
		ending.Stop = ir.StopLimit
	case outcome.reason == "content_filter", outcome.refusal != "":
		ending.Stop = ir.StopRefusal
	case outcome.called:
		ending.Stop = ir.StopTool
	}

	return ending
}
