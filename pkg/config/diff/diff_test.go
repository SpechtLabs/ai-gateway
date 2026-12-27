package diff_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/config/diff"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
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
		ModelGroups:           map[string][]string{"all": {"*"}, "fable": {"fable"}},
		RestrictedModelGroups: []string{"fable"},
		Budgets:               []config.Budget{{Name: "weekly", Default: &config.Limit{Dollars: 40}}},
	}
}

const (
	access = `policy test.access: GatewayAccess@1

when true {
  models(reason: everyone, groups: ["all"])
}

when "engineering" in user.groups {
  models(reason: engineers, groups: ["fable"])
}
`

	models = `policy test.models: GatewayModel@1

when true {
  route(reason: every_model, via: [Step(upstream: "bedrock"), Step(upstream: "foundry")])
}
`

	budgets = `policy test.budget: GatewayBudget@1

when "nobody" in user.groups {
  limit(reason: none, budget: "weekly", dollars: 1)
}
`
)

func TestCompare(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		// rules are the policies after the change, in the order access,
		// models, budgets.
		rules  [3]string
		change func(settings *config.Config)
		groups []string
		want   []diff.Change
	}{
		{name: "nothing", rules: [3]string{access, models, budgets}},
		{
			// The groups a tree tests are asked for, on both sides.
			name:  "a rule moves from one group to another",
			rules: [3]string{strings.Replace(access, `"engineering" in user.groups`, `"research" in user.groups`, 1), models, budgets},
			want:  []diff.Change{{Kind: "access", Subject: "group engineering", Before: "fable"}, {Kind: "access", Subject: "group research", After: "fable"}},
		},
		{
			name:  "another order",
			rules: [3]string{access, strings.Replace(models, `Step(upstream: "bedrock"), Step(upstream: "foundry")`, `Step(upstream: "foundry"), Step(upstream: "bedrock")`, 1), budgets},
			want:  []diff.Change{{Kind: "route", Subject: "opus", Before: "bedrock (b-opus), then foundry (f-opus)", After: "foundry (f-opus), then bedrock (b-opus)"}, {Kind: "price", Subject: "opus", Before: "bedrock $5 in / $5 out, foundry $5 in / $5 out", After: "foundry $5 in / $5 out, bedrock $5 in / $5 out"}},
		},
		{
			name:  "a retention rule",
			rules: [3]string{access, "policy test.models: GatewayModel@1\n\nmatch model.name {\n  \"fable\" => route(reason: not_stored, via: [Step(upstream: \"bedrock\"), Step(upstream: \"foundry\")], retention: none)\n  like \"*\" => route(reason: every_model, via: [Step(upstream: \"bedrock\"), Step(upstream: \"foundry\")])\n}\n", budgets},
			want:  []diff.Change{{Kind: "retention", Subject: "fable", Before: "no rule", After: "zero retention"}},
		},
		{
			name:  "a larger budget for another group",
			rules: [3]string{access, models, strings.Replace(strings.Replace(budgets, "nobody", "research", 1), "dollars: 1", "dollars: 90", 1)},
			want:  []diff.Change{{Kind: "budget", Subject: "group nobody", Before: "weekly $1.00", After: "weekly $40.00"}, {Kind: "budget", Subject: "group research", Before: "weekly $40.00", After: "weekly $90.00"}},
		},
		{
			// A rule for one person is found for no group: the comparison
			// asks for groups, and says so.
			name:  "a change for a single person is not found",
			rules: [3]string{access, models, budgets + "\nwhen user.name == \"eva@example.com\" {\n  limit(reason: her_own, budget: \"weekly\", dollars: 900)\n}\n"},
		},
		{
			name:   "a group that is asked for by name and tested by no rule",
			rules:  [3]string{access, models, budgets},
			groups: []string{"sales"},
		},
		{
			name:   "a group the configuration names is asked for",
			rules:  [3]string{"policy test.access: GatewayAccess@1\n\nwhen true {\n  models(reason: everyone, groups: [\"all\", \"fable\"])\n}\n", models, budgets},
			change: func(settings *config.Config) { settings.Auth.ViewerGroups = []string{"readers"} },
			want: []diff.Change{
				{Kind: "access", Subject: "everyone else", After: "fable"},
				{Kind: "access", Subject: "group nobody", After: "fable"}, {Kind: "access", Subject: "group readers", After: "fable"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			before := diff.Side{Settings: settings(), Policies: policytest.Set(t, access, models, budgets)}
			after := diff.Side{Settings: settings(), Policies: policytest.Set(t, tc.rules[0], tc.rules[1], tc.rules[2])}

			if tc.change != nil {
				tc.change(before.Settings)
				tc.change(after.Settings)
			}

			if got := diff.Compare(t.Context(), before, after, tc.groups); !slices.Equal(got, tc.want) {
				t.Errorf("Compare() =\n%+v\nwant\n%+v", got, tc.want)
			}
		})
	}
}
