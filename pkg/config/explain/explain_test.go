package explain_test

import (
	"slices"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/config/explain"
	"github.com/spechtlabs/ai-gateway/pkg/config/lock"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
)

func TestExplain(t *testing.T) {
	t.Parallel()

	rate := func(value float64) *float64 { return &value }
	written := func() *config.Config {
		return &config.Config{
			Models:      []config.Model{{Name: "sol"}},
			ModelGroups: map[string][]string{"frontier": {"sol"}},
			Auth:        config.Auth{ViewerGroups: []string{"security", "engineering", "sales"}},
			Upstreams: map[string]config.Upstream{"foundry": {Residency: "eu", Discount: 10, Models: []config.UpstreamModel{
				{Model: "sol", Price: config.Price{Rates: config.Rates{Input: rate(4.4)}}},
			}}},
		}
	}
	locked := &lock.File{Upstreams: map[string][]lock.Model{"foundry": {{
		Model: "sol", ID: "sol", Price: config.Price{Rates: config.Rates{Input: rate(4), Output: rate(20)}}, Sources: map[string]string{"price.output": "azure price list"},
	}}}}

	effective := written()
	locked.Apply(effective)

	rules := policytest.Set(t,
		"policy test.access: GatewayAccess@1\n\nwhen \"security\" in user.groups or \"engineering\" in user.groups {\n  models(reason: builders, groups: [\"frontier\"])\n}\n",
		"policy test.models: GatewayModel@1\n\nmatch model.name {\n  \"best\" => serve(reason: short_name, as: \"sol\")\n  like \"*\" => route(reason: only_there, via: [Step(upstream: \"foundry\", until: 80)], retention: none)\n}\n",
	)

	// A name that a rule answers with another model is explained as it.
	found := explain.Explain(t.Context(), written(), locked, effective, rules, "best", "")
	if len(found) != 1 {
		t.Fatalf("found %d models, want 1", len(found))
	}

	for _, want := range []explain.Value{
		{Name: "id", Value: "sol", Origin: "catalog"},
		{Name: "price.input", Value: "4.4", Origin: "config, catalog says 4"},
		{Name: "price.output", Value: "18", Origin: "catalog (azure price list) says 20, minus the discount of 10%"},
		{Name: "serve", Value: "best is answered by another model", Origin: "policies (b.sigil:4, short_name)"},
		{Name: "model", Value: "sol", Origin: "policies (b.sigil:4)"},
		{Name: "route", Value: "foundry until 80% of its quota", Origin: "policies (b.sigil:5, only_there)"},
		{Name: "require", Value: "zero retention, needs a current proof", Origin: "policies (b.sigil:5, only_there)"},
		{Name: "access", Value: "engineering, security", Origin: "policies"},
	} {
		if !slices.Contains(found[0].Values, want) {
			t.Errorf("%+v is missing in %+v", want, found[0].Values)
		}
	}
}
