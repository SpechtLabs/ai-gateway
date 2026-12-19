package diff_test

import (
	"slices"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/config/diff"
)

func settings() *config.Config {
	price := func(value float64) config.Price {
		return config.Price{Input: &value, Output: &value}
	}

	return &config.Config{
		Models: []config.Model{{Name: "opus"}, {Name: "fable"}},
		Upstreams: map[string]config.Upstream{
			"bedrock": {Models: []config.UpstreamModel{{Model: "opus", ID: "b-opus", Price: price(5)}, {Model: "fable", ID: "b-fable", Price: price(9)}}},
			"foundry": {Models: []config.UpstreamModel{{Model: "opus", ID: "f-opus", Price: price(5)}}},
		},
		Routes:      []config.Route{{Models: []string{"*"}, Upstreams: []string{"bedrock", "foundry"}}},
		ModelGroups: map[string][]string{"all": {"*"}, "fable": {"fable"}},
		ModelAccess: config.ModelAccess{Restricted: []string{"fable"}, Default: []string{"all"}, Grants: []config.Grant{{Group: "engineering", Models: []string{"all", "fable"}}}},
		Budgets:     []config.Budget{{Name: "weekly", Default: &config.Limit{Dollars: 40}}},
	}
}

func TestCompare(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		change func(settings *config.Config)
		want   []diff.Change
	}{
		{name: "nothing", change: func(*config.Config) {}},
		{
			name:   "a group loses a model",
			change: func(settings *config.Config) { settings.ModelAccess.Grants[0].Models = []string{"all"} },
			want:   []diff.Change{{Kind: "access", Subject: "group engineering", Before: "fable"}},
		},
		{
			name:   "another order",
			change: func(settings *config.Config) { settings.Routes[0].Upstreams = []string{"foundry", "bedrock"} },
			want:   []diff.Change{{Kind: "route", Subject: "opus", Before: "bedrock (b-opus), then foundry (f-opus)", After: "foundry (f-opus), then bedrock (b-opus)"}, {Kind: "price", Subject: "opus", Before: "bedrock $5 in / $5 out, foundry $5 in / $5 out", After: "foundry $5 in / $5 out, bedrock $5 in / $5 out"}},
		},
		{
			name: "a retention rule",
			change: func(settings *config.Config) {
				settings.DataPolicies = []config.DataPolicy{{Models: []string{"fable"}, Retention: config.RetentionNone}}
			},
			want: []diff.Change{{Kind: "retention", Subject: "fable", Before: "no rule", After: "zero retention"}},
		},
		{
			name: "a larger budget for a new group",
			change: func(settings *config.Config) {
				settings.Budgets[0].Limits = []config.BudgetLimit{{Group: "research", Limit: config.Limit{Dollars: 90}}}
			},
			want: []diff.Change{{Kind: "budget", Subject: "group research", Before: "weekly $40.00", After: "weekly $90.00"}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			after := settings()
			tc.change(after)

			if got := diff.Compare(settings(), after); !slices.Equal(got, tc.want) {
				t.Errorf("Compare() =\n%+v\nwant\n%+v", got, tc.want)
			}
		})
	}
}
