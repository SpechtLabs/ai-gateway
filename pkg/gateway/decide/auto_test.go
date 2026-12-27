package decide_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

// smallForSales gives everybody every model, and sales the small ones only.
const smallForSales = `policy test.access: GatewayAccess@1

when "sales" not in user.groups {
  models(reason: everyone, groups: ["all"])
}

when "sales" in user.groups {
  models(reason: sales_plan, groups: ["small"])
}
`

func TestAuto(t *testing.T) {
	t.Parallel()

	without := false
	settings := &config.Config{
		ModelGroups: map[string][]string{"all": {"*"}, "small": {"haiku", "sonnet", "auto"}},
		Models: []config.Model{{Name: "opus"}, {Name: "sonnet"}, {Name: "haiku"}, {Name: "auto", Auto: &config.AutoModel{
			Default: "sonnet",
			Rules: []config.AutoRule{
				{Model: "opus", Effort: []string{"xhigh", "max"}},
				{Model: "haiku", MaxPromptBytes: 4000, Tools: &without},
			},
		}}},
	}
	decider := decide.New(settings, policytest.Engine(t, smallForSales, policytest.Route("main")), nil, nil)

	cases := []struct {
		name  string
		group string
		facts decide.Facts
		want  string
	}{
		{name: "small and plain", facts: decide.Facts{PromptBytes: 200}, want: "haiku"},
		{name: "small with tools", facts: decide.Facts{PromptBytes: 200, Tools: true}, want: "sonnet"},
		{name: "large", facts: decide.Facts{PromptBytes: 90_000}, want: "sonnet"},
		{name: "hard", facts: decide.Facts{PromptBytes: 200, Effort: "max"}, want: "opus"},
		{name: "ordinary effort", facts: decide.Facts{PromptBytes: 90_000, Effort: "high"}, want: "sonnet"},
		// Nobody gets a model through an auto model that they may not use.
		{name: "hard without access", group: "sales", facts: decide.Facts{PromptBytes: 90_000, Effort: "max"}, want: "sonnet"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			principal := identity.Principal{ID: "test:eva"}
			if tc.group != "" {
				principal.Groups = []string{tc.group}
			}

			if got, isAuto := decider.For(t.Context(), principal).Auto(t.Context(), "auto", tc.facts); !isAuto || got != tc.want {
				t.Errorf("Auto() = %q, %v, want %q", got, isAuto, tc.want)
			}
		})
	}

	if _, isAuto := decider.For(t.Context(), identity.Principal{}).Auto(t.Context(), "opus", decide.Facts{}); isAuto {
		t.Error("a real model counts as an auto model")
	}
}
