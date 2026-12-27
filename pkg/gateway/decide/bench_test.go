package decide_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/client"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

const benchAccess = `policy bench.access: GatewayAccess@1

when "ci" not in user.groups {
  models(reason: everyone, groups: ["general"])
}

when "engineering" in user.groups {
  models(reason: engineering_builds_with_it, groups: ["fable"])
}
`

const benchModels = `policy bench.models: GatewayModel@1

match model.name {
  "opus" => serve(reason: short_name, as: "claude-opus-5-5")
  like "claude-fable-*" => route(reason: must_not_be_stored, via: [Step(upstream: "bedrock")], retention: none)
  like "claude-*" => route(reason: bedrock_first, via: [Step(upstream: "bedrock"), Step(upstream: "foundry")])
  like "gpt-*" => route(reason: fill_bedrock_quota, via: [Step(upstream: "bedrock", until: 80), Step(upstream: "foundry")])
}
`

const benchTranslation = policytest.AnyFormat + `
when upstream == "bedrock" and model.name like "gpt-*" {
  drop(reason: bedrock_rejects_it, params: ["tool_choice"])
}
`

const benchBudget = `policy bench.budget: GatewayBudget@1

when "engineering" in user.groups {
  limit(reason: engineering_plan, budget: "weekly", dollars: 600)
}
`

// benchSettings is a small deployment: two upstreams, both with every
// model, and a restricted model group.
func benchSettings() *config.Config {
	models := []config.UpstreamModel{{Model: "claude-opus-5-5", Formats: []string{"messages"}}, {Model: "gpt-6.1-sol", Formats: []string{"responses", "chat"}}}

	return &config.Config{
		Upstreams:             map[string]config.Upstream{"bedrock": {Models: models}, "foundry": {Models: models}},
		ModelGroups:           map[string][]string{"general": {"*"}, "fable": {"claude-fable-*"}},
		RestrictedModelGroups: []string{"fable"},
		Models:                []config.Model{{Name: "claude-opus-5-5"}, {Name: "gpt-6.1-sol"}, {Name: "opus", DisplayName: "Opus"}},
	}
}

// BenchmarkDecide measures one decision with everything the policies are
// asked for it: who may use the model, where it runs, the limits of the
// person, and the translation for each of the two upstreams. Before the
// policies decided, the same decision read the YAML keys and took about
// 1.3 µs with 7 allocations on the same machine.
func BenchmarkDecide(b *testing.B) {
	decider := decide.New(benchSettings(), policytest.Engine(b, benchAccess, benchModels, benchTranslation, benchBudget), retention.NewGate(nil), nil)
	principal := identity.Principal{ID: "test:eva", Groups: []string{"engineering"}}

	cases := []struct {
		name   string
		model  string
		format protocol.Format
	}{
		{name: "same format", model: "claude-opus-5-5", format: protocol.FormatMessages},
		{name: "another name", model: "opus", format: protocol.FormatMessages},
		{name: "translated", model: "gpt-6.1-sol", format: protocol.FormatMessages},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()

			for b.Loop() {
				view := decider.For(b.Context(), principal)
				if _, refusal := view.Decide(b.Context(), decide.Request{Model: tc.model, Format: tc.format, Client: client.Info{Name: "claude-code"}}); refusal != nil {
					b.Fatal(refusal.Problem.Display())
				}
			}
		})
	}
}

// BenchmarkOffers measures the list of models of one person: the access
// once, and the plan of every model of the inventory.
func BenchmarkOffers(b *testing.B) {
	decider := decide.New(benchSettings(), policytest.Engine(b, benchAccess, benchModels, benchTranslation, benchBudget), retention.NewGate(nil), nil)
	principal := identity.Principal{ID: "test:eva", Groups: []string{"engineering"}}

	b.ReportAllocs()

	for b.Loop() {
		if offers := decider.For(b.Context(), principal).Offers(b.Context()); len(offers) != 3 {
			b.Fatalf("offers = %d", len(offers))
		}
	}
}
