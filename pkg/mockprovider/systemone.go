package mockprovider

import (
	"slices"
	"strconv"

	"github.com/tidwall/gjson"
)

// systemOne answers typed questions about a state, always the same way: yes,
// the first choice in the alphabet, or the highest score. Microsoft shows no
// answer, so this follows OpenRouter's schema:
// https://openrouter.ai/docs/api/api-reference/systemone/submit-a-system-one-request
type systemOne struct{}

var _ format = systemOne{}

func (systemOne) name() string { return "systemone" }

func (systemOne) prompt(body gjson.Result) (text, opening string) {
	return raws(body, "questions", "state"), body.Get("questions").Raw
}

func (systemOne) conversation(gjson.Result, vault) conversation { return conversation{} }

func (systemOne) unreadable(body gjson.Result, _ vault, _ Wording) *problem {
	if !body.Get("state").Exists() || !body.Get("questions").IsObject() || body.Get("stream").Bool() {
		return &problem{status: 400, code: codeOf(400), message: "state and questions are required, and stream is not supported"}
	}

	return nil
}

func (systemOne) problem(refused problem) any { return openAIProblem(refused) }

func (systemOne systemOne) answer(exchange *exchange) {
	answers := map[string]any{}

	exchange.body.Get("questions").ForEach(func(name, question gjson.Result) bool {
		answers[name.String()] = decide(question)

		return true
	})

	// One piece for each answer.
	exchange.reply = reply{}
	for range answers {
		exchange.reply.blocks = append(exchange.reply.blocks, block{kind: blockText, pieces: []string{""}})
	}

	exchange.whole(systemOne, map[string]any{
		"id": id("dec_"), "model": exchange.body.Get("model").String(), "answers": answers,
		"usage": map[string]int{"input_tokens": exchange.tokens.total(), "output_tokens": exchange.reply.tokens()},
	})
}

func decide(question gjson.Result) map[string]any {
	criteria := question.Get("criteria")
	probabilities := map[string]float64{}

	switch question.Get("type").String() {
	case "choice":
		labels := make([]string, 0, len(criteria.Map()))
		for label := range criteria.Map() {
			labels = append(labels, label)
			probabilities[label] = 0
		}

		if len(labels) == 0 {
			break
		}

		chosen := slices.Min(labels)
		probabilities[chosen] = 1

		return map[string]any{"type": "choice", "choice": chosen, "probabilities": probabilities, "confidence": 1}
	case "score":
		legend := map[string]string{}
		highest := len(criteria.Array()) - 1

		for index, text := range criteria.Array() {
			legend[strconv.Itoa(index)] = text.String()
			probabilities[strconv.Itoa(index)] = 0
		}

		probabilities[strconv.Itoa(highest)] = 1

		return map[string]any{"type": "score", "score": highest, "legend": legend, "probabilities": probabilities, "confidence": 1}
	}

	return map[string]any{"type": "noul", "noul": 1}
}
