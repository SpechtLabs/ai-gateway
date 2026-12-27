package access_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/guard/access"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
)

const rules = `policy test.access: GatewayAccess@1

when "ci" not in user.groups and "sales" not in user.groups {
  models(reason: everyone, groups: ["general"])
}

when "engineering" in user.groups {
  models(reason: engineering_builds_with_it, groups: ["fable"])
}

when "security" in user.groups {
  models(reason: security_research, groups: ["daybreak"])
}

when "sales" in user.groups {
  models(reason: sales_writes_mail, groups: ["sonnet"])
}

when user.id == "github-actions:example-org/reviewer" {
  models(reason: review_pipeline, groups: ["sonnet"])
}
`

func TestAllows(t *testing.T) {
	t.Parallel()

	set := policytest.Set(t, rules)
	groups := access.New(map[string][]string{
		"sonnet": {"claude-sonnet-*"}, "fable": {"claude-fable-*"}, "daybreak": {"gpt-daybreak-*"}, "general": {"*"},
	}, []string{"fable", "daybreak"})

	cases := []struct {
		name  string
		user  policy.User
		model string
		want  string
	}{
		{name: "everyone", model: "claude-opus-5-5", want: "general a.sigil:4"},
		{name: "a wide group never includes a restricted one", model: "claude-fable-5-2"},
		{name: "an unknown group counts as none", user: policy.User{Groups: []string{"typo"}}, model: "claude-fable-5-2"},
		{name: "engineering gets fable", user: policy.User{Groups: []string{"engineering"}}, model: "claude-fable-5-2", want: "fable a.sigil:8"},
		{name: "engineering gets no daybreak", user: policy.User{Groups: []string{"engineering"}}, model: "gpt-daybreak-blue-6-sol"},
		{name: "security gets daybreak", user: policy.User{Groups: []string{"security"}}, model: "gpt-daybreak-blue-6-sol", want: "daybreak a.sigil:12"},
		{name: "sales gets sonnet", user: policy.User{Groups: []string{"sales"}}, model: "claude-sonnet-5-5", want: "sonnet a.sigil:16"},
		{name: "sales gets nothing else", user: policy.User{Groups: []string{"sales"}}, model: "claude-opus-5-5"},
		{name: "grants add up", user: policy.User{Groups: []string{"sales", "security"}}, model: "gpt-daybreak-blue-6-sol", want: "daybreak a.sigil:12"},
		// Pipelines sign in with a token of their own. Only the ones that
		// are named get a model, each its own.
		{name: "a named pipeline gets its model", user: policy.User{ID: "github-actions:example-org/reviewer", Groups: []string{"ci"}}, model: "claude-sonnet-5-5", want: "sonnet a.sigil:20"},
		{name: "and no other", user: policy.User{ID: "github-actions:example-org/reviewer", Groups: []string{"ci"}}, model: "claude-opus-5-5"},
		{name: "a pipeline nobody named gets nothing", user: policy.User{ID: "github-actions:example-org/unknown", Groups: []string{"ci"}}, model: "claude-sonnet-5-5"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			given, accessErr := set.Access(t.Context(), policy.AccessInput{User: tc.user})
			if accessErr != nil {
				t.Fatal(accessErr.Display())
			}

			granted := groups.For(given.Models)
			grant, allowed := granted.Grant(tc.model)

			got := ""
			if allowed {
				got = grant.Group + " " + grant.Rule
			}

			if got != tc.want || granted.Allows(tc.model) != (tc.want != "") {
				t.Errorf("Grant = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGroups(t *testing.T) {
	t.Parallel()

	groups := access.New(map[string][]string{"fable": {"claude-fable-*"}, "general": {"*"}}, []string{"fable"})

	if got := groups.Of("claude-fable-5-2"); len(got) != 2 || got[0] != "fable" || got[1] != "general" {
		t.Errorf("Of = %v", got)
	}

	if !groups.Restricted("claude-fable-5-2") || groups.Restricted("claude-opus-5-5") {
		t.Error("the restricted group is wrong")
	}
}
