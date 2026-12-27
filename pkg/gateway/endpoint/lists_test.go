package endpoint_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

// listingRules give engineers the large model, and answer three names with
// another model.
var listingRules = []string{
	`policy test.access: GatewayAccess@1

when true {
  models(reason: everyone, groups: ["all"])
}

when "engineering" in user.groups {
  models(reason: engineers, groups: ["large"])
}
`,
	`policy test.models: GatewayModel@1

match model.name {
  in ["opus", "opus-long"] => serve(reason: short_name, as: "claude-opus-5-5")
  "tiny" => serve(reason: short_name, as: "small")
  like "*" => route(reason: every_model, via: [Step(upstream: "a")])
}
`,
}

// listing is a gateway whose lists have everything in them: a model with
// tiers, a name for another model that is listed and one that isn't, and
// an auto model over a large and a small model.
func listing() *fleet {
	yes, no, cheap, dear := true, false, 1.0, 2.0

	return newRuledFleet(nil, nil, func(settings *config.Config) {
		large := priced("claude-opus-5-5", "vendor/opus")
		large.Limits = config.Limits{ContextWindow: 1_000_000, MaxOutput: 128_000}
		// What the catalog found at the provider, as the lock file has it.
		large.Capabilities = config.Capabilities{Vision: &yes, PDF: &yes, Tools: &yes, Reasoning: &yes}
		large.Price.Tiers = []config.Tier{{AboveInputTokens: 200_000, Input: &dear, Output: &dear, CacheRead: &cheap, CacheWrite: &dear}}

		small := priced("small", "vendor/small")
		small.Limits = config.Limits{ContextWindow: 200_000, MaxOutput: 8_000}
		small.Capabilities = config.Capabilities{Vision: &no, Tools: &yes, Reasoning: &no, WebSearch: &no}

		unknown := priced("mystery", "vendor/mystery")

		settings.Upstreams = map[string]config.Upstream{"a": {Models: []config.UpstreamModel{large, small, unknown}}}
		settings.ModelGroups = map[string][]string{"all": {"*"}, "large": {"claude-opus-5-5"}}
		settings.RestrictedModelGroups = []string{"large"}
		settings.Models = []config.Model{
			{Name: "claude-opus-5-5", DisplayName: "Opus", Metadata: map[string]any{"tool": map[string]any{"tier": "best"}}},
			{Name: "small"}, {Name: "mystery"},
			{Name: "auto", Auto: &config.AutoModel{Default: "claude-opus-5-5", Rules: []config.AutoRule{{Model: "small", MaxPromptBytes: 4000}}}},
			{Name: "auto-small", Auto: &config.AutoModel{Default: "small", Rules: []config.AutoRule{{Model: "claude-opus-5-5", Effort: []string{"max"}}}}},
			// Names a rule answers with another model. `opus` works as
			// well and is in no list, because it has no entry here.
			{Name: "opus-long", DisplayName: "Opus for long sessions", Metadata: map[string]any{"tool": map[string]any{"context": "1m"}}},
			{Name: "tiny", Metadata: map[string]any{"note": "for commit messages"}},
		}
	}, listingRules)
}

func (fleet *fleet) list(t *testing.T, path string, header map[string]string) string {
	t.Helper()

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody)
	request.Header.Set("Authorization", "Bearer eva")

	for name, value := range header {
		request.Header.Set(name, value)
	}

	recorder := httptest.NewRecorder()
	fleet.handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, recorder.Code, recorder.Body)
	}

	return recorder.Body.String()
}

// A name that a rule answers with another model, and that the model list
// has, is a line of its own in every list, marked as an alias, with the
// numbers of the model behind it. One the list doesn't have stays a name
// that works and nothing more. Nobody sees the name of a model they may
// not use.
func TestAliasesAreListed(t *testing.T) {
	t.Parallel()

	engineer := func(fleet *fleet) *fleet {
		fleet.verifier.Principals["eva"] = principalOf("test:eva", "engineering")

		return fleet
	}

	cases := []struct {
		name   string
		fleet  *fleet
		path   string
		header map[string]string
		names  string
		want   map[string]string
	}{
		{
			name: "OpenAI's list", fleet: engineer(listing()), path: "/v1/models", names: "data.#.id",
			want: map[string]string{
				"data.#.id":                              `["claude-opus-5-5","small","mystery","auto","auto-small","opus-long","tiny"]`,
				`data.#(id=="opus-long").alias_of`:       "claude-opus-5-5",
				`data.#(id=="opus-long").display_name`:   "Opus for long sessions",
				`data.#(id=="opus-long").context_window`: "1000000",
				`data.#(id=="opus-long").formats`:        `["messages"]`,
				`data.#(id=="small").capabilities`:       `{"reasoning":false,"tools":true,"vision":false}`,
				`data.#(id=="mystery").capabilities`:     "",
				`data.#(id=="opus-long").metadata`:       `{"tool":{"context":"1m"}}`,
				`data.#(id=="tiny").alias_of`:            "small",
				`data.#(id=="tiny").metadata.note`:       "for commit messages",
				`data.#(id=="claude-opus-5-5").alias_of`: "",
			},
		},
		{
			name: "Anthropic's list", fleet: engineer(listing()), path: "/v1/models", header: map[string]string{"Anthropic-Version": "2023-06-01"},
			want: map[string]string{
				`data.#(id=="opus-long").alias_of`:         "claude-opus-5-5",
				`data.#(id=="opus-long").display_name`:     "Opus for long sessions",
				`data.#(id=="opus-long").max_input_tokens`: "1000000",
				`data.#(id=="tiny").display_name`:          "tiny",
				`data.#(id=="opus")`:                       "",
			},
		},
		{
			name: "LiteLLM's list", fleet: engineer(listing()), path: "/model/info",
			want: map[string]string{
				`data.#(model_name=="opus-long").litellm_params.model`:    "claude-opus-5-5",
				`data.#(model_name=="opus-long").model_info.alias_of`:     "claude-opus-5-5",
				`data.#(model_name=="opus-long").model_info.id`:           "opus-long",
				`data.#(model_name=="opus-long").model_info.tool.context`: "1m",
				// The alias has its own metadata, not the model's too.
				`data.#(model_name=="opus-long").model_info.tool.tier`:            "",
				`data.#(model_name=="claude-opus-5-5").model_info.tool.tier`:      "best",
				`data.#(model_name=="claude-opus-5-5").litellm_params.model`:      "claude-opus-5-5",
				`data.#(model_name=="opus-long").model_info.access_groups.#`:      "2",
				`data.#(model_name=="opus-long").model_info.max_output_tokens`:    "128000",
				`data.#(model_name=="opus-long").model_info.supports_vision`:      "true",
				`data.#(model_name=="opus")`:                                      "",
				`data.#(model_name=="tiny").model_info.supports_vision`:           "false",
				`data.#(model_name=="tiny").model_info.note`:                      "for commit messages",
				`data.#(model_name=="tiny").model_info.input_cost_per_token`:      "0.000001",
				`data.#(model_name=="tiny").model_info.supports_pdf_input`:        "",
				`data.#(model_name=="tiny").model_info.supports_function_calling`: "true",
			},
		},
		{
			// Without the group, the large model and its alias are gone.
			name: "somebody without the model", fleet: listing(), path: "/v1/models",
			want: map[string]string{"data.#.id": `["small","mystery","auto-small","tiny"]`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			body := tc.fleet.list(t, tc.path, tc.header)
			for path, want := range tc.want {
				if got := gjson.Get(body, path).String(); got != want {
					t.Errorf("%s = %q, want %q in %s", path, got, want, body)
				}
			}
		})
	}
}

// Tools written for LiteLLM read more from `model_info` than names and
// prices. They get what the catalog knows, under LiteLLM's names, and no
// key at all for what it doesn't: a tool takes a missing key as "unknown"
// and a false one as "no".
func TestModelInfoSaysWhatIsKnown(t *testing.T) {
	t.Parallel()

	fleet := listing()
	fleet.verifier.Principals["eva"] = principalOf("test:eva", "engineering")

	for _, path := range []string{"/model/info", "/v1/model/info"} {
		body := fleet.list(t, path, nil)

		cases := map[string]map[string]string{
			"claude-opus-5-5": {
				"context_window": "1000000", "max_input_tokens": "1000000", "max_output_tokens": "128000", "max_tokens": "128000",
				"supports_vision": "true", "supports_pdf_input": "true", "supports_function_calling": "true", "supports_reasoning": "true",
				"input_modalities": `["text","image","pdf"]`, "mode": "chat",
				"input_cost_per_token": "0.000001", "output_cost_per_token": "0.000001", "cache_read_input_token_cost": "0.000001",
				"cache_creation_input_token_cost": "0.000001", "cache_creation_input_token_cost_above_1hr": "0.000001",
				"input_cost_per_token_above_200k_tokens": "0.000002", "output_cost_per_token_above_200k_tokens": "0.000002",
				"cache_read_input_token_cost_above_200k_tokens": "0.000001", "cache_creation_input_token_cost_above_200k_tokens": "0.000002",
			},
			"small": {
				"context_window": "200000", "supports_vision": "false", "supports_function_calling": "true", "supports_reasoning": "false",
				"supports_pdf_input": "", "input_modalities": `["text"]`, "input_cost_per_token_above_200k_tokens": "",
			},
			"mystery": {
				"context_window": "", "max_input_tokens": "", "supports_vision": "", "supports_pdf_input": "", "supports_function_calling": "",
				"supports_reasoning": "", "input_modalities": "", "input_cost_per_token": "0.000001",
			},
		}

		for model, wants := range cases {
			info := gjson.Get(body, `data.#(model_name=="`+model+`").model_info`)
			for name, want := range wants {
				if got := info.Get(name).String(); got != want {
					t.Errorf("%s: %s of %s = %q, want %q in %s", path, name, model, got, want, info.Raw)
				}
			}
		}

		// Nothing about where the models run.
		if strings.Contains(body, "vendor/") {
			t.Errorf("%s names what the provider is sent: %s", path, body)
		}
	}
}

// A client sizes its requests by what the list says about `auto`, and the
// name can stand for any of its models. So the list has the smallest limit
// of all of them, and an ability only if every one has it. A model the
// person may not use is never picked, and doesn't count.
func TestAutoModelsShowTheirSmallestModel(t *testing.T) {
	t.Parallel()

	engineer := listing()
	engineer.verifier.Principals["eva"] = principalOf("test:eva", "engineering")

	cases := []struct {
		name  string
		fleet *fleet
		model string
		want  map[string]string
	}{
		{name: "the default is the large one", fleet: engineer, model: "auto", want: map[string]string{
			"context_window": "200000", "max_output_tokens": "8000", "supports_vision": "false", "supports_reasoning": "false",
			"supports_function_calling": "true", "supports_pdf_input": "", "input_modalities": `["text"]`,
			// The price is the default's: the list has room for one.
			"input_cost_per_token_above_200k_tokens": "0.000002",
		}},
		{name: "the default is the small one", fleet: engineer, model: "auto-small", want: map[string]string{
			"context_window": "200000", "max_output_tokens": "8000", "supports_vision": "false", "supports_function_calling": "true",
		}},
		{name: "a rule for a model the person may not use", fleet: listing(), model: "auto-small", want: map[string]string{
			"context_window": "200000", "max_output_tokens": "8000", "supports_vision": "false", "supports_reasoning": "false",
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			info := gjson.Get(tc.fleet.list(t, "/model/info", nil), `data.#(model_name=="`+tc.model+`").model_info`)
			for name, want := range tc.want {
				if got := info.Get(name).String(); got != want {
					t.Errorf("%s = %q, want %q in %s", name, got, want, info.Raw)
				}
			}
		})
	}

	listed := gjson.Get(engineer.list(t, "/v1/models", nil), `data.#(id=="auto")`)
	if listed.Get("context_window").Int() != 200_000 || listed.Get("max_output_tokens").Int() != 8_000 {
		t.Errorf("/v1/models says %s about auto", listed.Raw)
	}
}
