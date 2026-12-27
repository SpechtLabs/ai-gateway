package endpoint_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

// dear adds a model that costs 8 dollars for a million tokens of input and
// 40 for output, next to `opus` at 1 dollar for either.
func dear(settings *config.Config) {
	input, output := 8.0, 40.0

	for name, upstream := range settings.Upstreams {
		upstream.Models = append(upstream.Models, config.UpstreamModel{
			Model: "fable", ID: name + "-fable", Price: config.Price{Rates: config.Rates{Input: &input, Output: &output}},
		})
		settings.Upstreams[name] = upstream
	}

	settings.Models = append(settings.Models, config.Model{Name: "fable"})
}

// cheapIsOpus answers the name `cheap` with `opus`.
const cheapIsOpus = `policy test.models: GatewayModel@1

match model.name {
  "cheap" => serve(reason: short_name, as: "opus")
  like "*" => route(reason: every_model, via: [Step(upstream: "a"), Step(upstream: "b")])
}
`

// Anthropic can answer with another model than the one asked for: a fallback
// after a refusal, or an advisor next to the main model. It then lists every
// attempt with its model, and the top-level usage covers the last one only.
// Each attempt costs what its own model costs.
func TestAnswerOfAnotherModel(t *testing.T) {
	t.Parallel()

	const (
		fallbacks = `,"fallbacks":[{"model":"cheap"}]`
		advisor   = `,"tools":[{"type":"advisor_20260301","name":"advisor","model":"fable"}]`
	)

	cases := []struct {
		name     string
		model    string
		more     string
		answer   string
		wantCost int64
		wantIn   int64
		wantOut  int64

		// wantModel is the model the record names: the one that wrote
		// the answer, under its configured name.
		wantModel string
	}{
		{
			name: "the model that was asked answers", model: "fable", more: fallbacks,
			answer:   `{"type":"message","model":"a-fable","usage":{"input_tokens":100,"output_tokens":50}}`,
			wantCost: 100*8 + 50*40, wantIn: 100, wantOut: 50, wantModel: "fable",
		},
		{
			name: "the fallback takes over after some output", model: "fable", more: fallbacks,
			answer: `{"type":"message","model":"cheap","usage":{"input_tokens":100,"output_tokens":50,"iterations":[` +
				`{"type":"message","model":"a-fable","input_tokens":100,"output_tokens":10},` +
				`{"type":"fallback_message","model":"cheap","input_tokens":100,"output_tokens":50}]}}`,
			wantCost: 100*8 + 10*40 + 100 + 50, wantIn: 200, wantOut: 60, wantModel: "opus",
		},
		{
			name: "the fallback answers alone, as for a conversation that fell back before", model: "fable", more: fallbacks,
			answer:   `{"type":"message","model":"opus","usage":{"input_tokens":100,"output_tokens":50}}`,
			wantCost: 150, wantIn: 100, wantOut: 50, wantModel: "opus",
		},
		{
			name: "a dated name of the fallback", model: "fable", more: fallbacks,
			answer:   `{"type":"message","model":"opus-20260101","usage":{"input_tokens":100,"output_tokens":50}}`,
			wantCost: 150, wantIn: 100, wantOut: 50, wantModel: "opus",
		},
		{
			name: "a longer name is another model, not a date", model: "fable", more: fallbacks,
			answer:   `{"type":"message","model":"opus-5","usage":{"input_tokens":100,"output_tokens":50}}`,
			wantCost: 100*8 + 50*40, wantIn: 100, wantOut: 50, wantModel: "fable",
		},
		{
			name: "an advisor that costs more than the model", model: "opus", more: advisor,
			answer: `{"type":"message","model":"a-opus","usage":{"input_tokens":100,"output_tokens":50,"iterations":[` +
				`{"type":"message","input_tokens":100,"output_tokens":20},` +
				`{"type":"advisor_message","model":"fable","input_tokens":300,"output_tokens":30,"cache_read_input_tokens":7},` +
				`{"type":"message","input_tokens":40,"output_tokens":30}]}}`,
			wantCost: 120 + (300*8 + 30*40 + 7*8) + 70, wantIn: 440, wantOut: 80, wantModel: "opus",
		},
		{
			name: "a model nobody named costs what the dearest one would", model: "opus", more: advisor,
			answer:   `{"type":"message","model":"surprise","usage":{"input_tokens":100,"output_tokens":50}}`,
			wantCost: 100*8 + 50*40, wantIn: 100, wantOut: 50, wantModel: "opus",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fleet := newRuledFleet(respond(200, "application/json", tc.answer), nil, dear, []string{cheapIsOpus})

			if got := fleet.post(t.Context(), "/v1/messages", prompt(tc.model, tc.more)); got.Code != 200 {
				t.Fatalf("answer = %d %s", got.Code, got.Body)
			}

			charged := fleet.store.Settlements()[0].Event
			if int64(charged.Cost) != tc.wantCost || charged.Usage.Input != tc.wantIn || charged.Usage.Output != tc.wantOut {
				t.Errorf("charged %d for %+v, want %d for %d in and %d out", charged.Cost, charged.Usage, tc.wantCost, tc.wantIn, tc.wantOut)
			}

			if charged.Model != tc.wantModel || charged.RequestedModel != tc.model || charged.ModelID != "a-"+tc.model {
				t.Errorf("the record names %q, asked %q at the provider as %q; want %q, with what the client sent (%q) and what the provider received kept",
					charged.Model, charged.RequestedModel, charged.ModelID, tc.wantModel, tc.model)
			}
		})
	}
}

// The same holds for a stream, where the attempts arrive with the last
// event.
func TestStreamOfAnotherModel(t *testing.T) {
	t.Parallel()

	stream := `data: {"type":"message_start","message":{"model":"a-fable","usage":{"input_tokens":100,"output_tokens":1}}}` + "\n\n" + delta +
		`data: {"type":"message_delta","usage":{"input_tokens":100,"output_tokens":50,"iterations":[` +
		`{"type":"message","model":"a-fable","input_tokens":100,"output_tokens":10},{"type":"fallback_message","model":"opus","input_tokens":100,"output_tokens":50}]}}` + "\n\n" +
		`data: {"type":"message_stop"}` + "\n\n"

	fleet := newRuledFleet(respond(200, "text/event-stream", stream), nil, dear, []string{cheapIsOpus})
	fleet.post(t.Context(), "/v1/messages", prompt("fable", `,"stream":true,"fallbacks":[{"model":"opus"}]`))

	charged := fleet.store.Settlements()[0].Event
	if charged.Cost != 100*8+10*40+150 {
		t.Errorf("charged %d for %+v, want %d", charged.Cost, charged.Usage, 100*8+10*40+150)
	}

	// The stream began under the name of the model that was asked.
	if charged.Model != "opus" || charged.RequestedModel != "fable" {
		t.Errorf("the record names %q for a request for %q, want opus for fable", charged.Model, charged.RequestedModel)
	}
}
