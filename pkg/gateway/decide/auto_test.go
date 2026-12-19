package decide_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

func TestAuto(t *testing.T) {
	t.Parallel()

	without := false
	settings := &config.Config{
		ModelGroups: map[string][]string{"all": {"*"}, "small": {"haiku", "sonnet", "auto"}},
		ModelAccess: config.ModelAccess{Default: []string{"all"}, Grants: []config.Grant{{Group: "sales", Models: []string{"small"}}}},
		Models: []config.Model{{Name: "opus"}, {Name: "sonnet"}, {Name: "haiku"}, {Name: "auto", Auto: &config.AutoModel{
			Default: "sonnet",
			Rules: []config.AutoRule{
				{Model: "opus", Effort: []string{"xhigh", "max"}},
				{Model: "haiku", MaxPromptBytes: 4000, Tools: &without},
			},
		}}},
	}
	decider := decide.New(settings, nil, nil)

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

			if got, isAuto := decider.Auto(principal, "auto", tc.facts); !isAuto || got != tc.want {
				t.Errorf("Auto() = %q, %v, want %q", got, isAuto, tc.want)
			}
		})
	}

	if _, isAuto := decider.Auto(identity.Principal{}, "opus", decide.Facts{}); isAuto {
		t.Error("a real model counts as an auto model")
	}
}
