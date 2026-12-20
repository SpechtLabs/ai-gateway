package access_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/access"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

// Pipelines and applications sign in with a token of their own. Only the
// ones that are named get a model, each its own.
func TestServiceAccounts(t *testing.T) {
	t.Parallel()

	policy := access.New(map[string][]string{"sonnet": {"claude-sonnet-*"}, "general": {"*"}}, config.ModelAccess{
		Default: []string{"general"},
		Grants: []config.Grant{
			{Group: "ci", Models: nil},
			{User: "example-org/reviewer", Models: []string{"sonnet"}},
			{User: "github-actions:example-org/builder", Models: []string{"general"}},
		},
	})

	cases := []struct {
		name  string
		user  string
		model string
		want  bool
	}{
		{name: "a named repository gets its model", user: "github-actions:example-org/reviewer", model: "claude-sonnet-5-5", want: true},
		{name: "and no other", user: "github-actions:example-org/reviewer", model: "claude-opus-5-5"},
		{name: "named with its issuer", user: "github-actions:example-org/builder", model: "claude-opus-5-5", want: true},
		{name: "a repository nobody named gets nothing", user: "github-actions:example-org/unknown", model: "claude-sonnet-5-5"},
		{name: "not even what everyone else gets", user: "github-actions:example-org/unknown", model: "claude-opus-5-5"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := policy.Allows(identity.Principal{ID: tc.user, Groups: []string{"ci"}}, tc.model); got != tc.want {
				t.Errorf("Allows = %t, want %t", got, tc.want)
			}
		})
	}
}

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
