package access_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/access"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

func TestAllows(t *testing.T) {
	t.Parallel()

	policy := access.New(map[string][]string{
		"sonnet": {"claude-sonnet-*"}, "fable": {"claude-fable-*"}, "daybreak": {"gpt-daybreak-*"}, "general": {"*"},
	}, config.ModelAccess{
		Restricted: []string{"fable", "daybreak"},
		Default:    []string{"general"},
		Grants: []config.Grant{
			{Group: "engineering", Models: []string{"general", "fable"}},
			{Group: "security", Models: []string{"general", "daybreak"}},
			{Group: "sales", Models: []string{"sonnet"}},
		},
	})

	cases := []struct {
		name   string
		groups []string
		model  string
		want   bool
	}{
		{name: "default", model: "claude-opus-5-5", want: true},
		{name: "default never includes restricted", model: "claude-fable-5-2"},
		{name: "unknown role counts as none", groups: []string{"typo"}, model: "claude-fable-5-2"},
		{name: "engineering gets fable", groups: []string{"engineering"}, model: "claude-fable-5-2", want: true},
		{name: "engineering gets no daybreak", groups: []string{"engineering"}, model: "gpt-daybreak-blue-6-sol"},
		{name: "security gets daybreak", groups: []string{"security"}, model: "gpt-daybreak-blue-6-sol", want: true},
		{name: "sales gets sonnet", groups: []string{"sales"}, model: "claude-sonnet-5-5", want: true},
		{name: "sales gets nothing else", groups: []string{"sales"}, model: "claude-opus-5-5"},
		{name: "grants add up", groups: []string{"sales", "security"}, model: "claude-opus-5-5", want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := policy.Allows(identity.Principal{Groups: tc.groups}, tc.model); got != tc.want {
				t.Errorf("Allows = %t, want %t", got, tc.want)
			}
		})
	}
}
