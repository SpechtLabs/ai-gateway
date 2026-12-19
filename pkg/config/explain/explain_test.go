package explain_test

import (
	"slices"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/config/explain"
	"github.com/spechtlabs/ai-gateway/pkg/config/lock"
)

func TestExplain(t *testing.T) {
	t.Parallel()

	rate := func(value float64) *float64 { return &value }
	written := func() *config.Config {
		return &config.Config{
			Models:      []config.Model{{Name: "sol"}},
			ModelGroups: map[string][]string{"frontier": {"sol"}},
			ModelAccess: config.ModelAccess{Grants: []config.Grant{{Group: "security", Models: []string{"frontier"}}, {Group: "engineering", Models: []string{"frontier"}}}},
			Routes:      []config.Route{{Models: []string{"*"}, Upstreams: []string{"foundry"}}},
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

	found := explain.Explain(written(), locked, effective, "sol", "")
	if len(found) != 1 {
		t.Fatalf("found %d models, want 1", len(found))
	}

	for _, want := range []explain.Value{
		{Name: "id", Value: "sol", Origin: "catalog"},
		{Name: "price.input", Value: "4.4", Origin: "config, catalog says 4"},
		{Name: "price.output", Value: "18", Origin: "catalog (azure price list) says 20, minus the discount of 10%"},
		{Name: "access", Value: "engineering, security", Origin: "config (modelAccess)"},
	} {
		if !slices.Contains(found[0].Values, want) {
			t.Errorf("%+v is missing in %+v", want, found[0].Values)
		}
	}
}
