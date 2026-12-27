package access_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/guard/access"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
)

const rules = `policy test.access: GatewayAccess@1

when "ci" not in user.groups and "sales" not in user.groups {
  models(reason: everyone, names: ["*"], except: ["claude-fable-*", "gpt-daybreak-*"])
}

when "engineering" in user.groups {
  models(reason: engineering_builds_with_it, names: ["claude-fable-*"])
}

when "security" in user.groups {
  models(reason: security_research, names: ["gpt-daybreak-*"])
}

when "sales" in user.groups {
  models(reason: sales_writes_mail, names: ["claude-sonnet-*"])
}

when user.id == "github-actions:example-org/reviewer" {
  models(reason: review_pipeline, names: ["claude-sonnet-*"])
}
`

func TestAllows(t *testing.T) {
	t.Parallel()

	set := policytest.Set(t, rules)
	cases := []struct {
		name  string
		user  policy.User
		model string
		want  string
	}{
		{name: "everyone", model: "claude-opus-5-5", want: "* a.sigil:4"},
		{name: "the wide grant leaves out what it excepts", model: "claude-fable-5-2"},
		{name: "an unknown group counts as none", user: policy.User{Groups: []string{"typo"}}, model: "claude-fable-5-2"},
		{name: "engineering gets fable", user: policy.User{Groups: []string{"engineering"}}, model: "claude-fable-5-2", want: "claude-fable-* a.sigil:8"},
		{name: "engineering gets no daybreak", user: policy.User{Groups: []string{"engineering"}}, model: "gpt-daybreak-blue-6-sol"},
		{name: "security gets daybreak", user: policy.User{Groups: []string{"security"}}, model: "gpt-daybreak-blue-6-sol", want: "gpt-daybreak-* a.sigil:12"},
		{name: "sales gets sonnet", user: policy.User{Groups: []string{"sales"}}, model: "claude-sonnet-5-5", want: "claude-sonnet-* a.sigil:16"},
		{name: "sales gets nothing else", user: policy.User{Groups: []string{"sales"}}, model: "claude-opus-5-5"},
		{name: "grants add up", user: policy.User{Groups: []string{"sales", "security"}}, model: "gpt-daybreak-blue-6-sol", want: "gpt-daybreak-* a.sigil:12"},
		// Pipelines sign in with a token of their own. Only the ones that
		// are named get a model, each its own.
		{name: "a named pipeline gets its model", user: policy.User{ID: "github-actions:example-org/reviewer", Groups: []string{"ci"}}, model: "claude-sonnet-5-5", want: "claude-sonnet-* a.sigil:20"},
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

			granted := access.For(given.Models)
			grant, allowed := granted.Grant(tc.model)

			got := ""
			if allowed {
				got = access.Pattern(grant, tc.model) + " " + grant.Rule
			}

			if got != tc.want || granted.Allows(tc.model) != (tc.want != "") {
				t.Errorf("Grant = %q, want %q", got, tc.want)
			}
		})
	}
}

// What one rule leaves out, another rule can grant, and the first grant in
// the order of the rules that covers a name is the one that counts.
func TestGrants(t *testing.T) {
	t.Parallel()

	wide := policy.Grant{Names: []string{"gpt-*", "*"}, Except: []string{"claude-fable-*", "gpt-daybreak-*"}, Rule: "a.sigil:4"}
	fable := policy.Grant{Names: []string{"claude-fable-5-2"}, Rule: "a.sigil:8"}
	claude := policy.Grant{Names: []string{"claude-*"}, Except: []string{"claude-fable-5-1"}, Rule: "a.sigil:12"}

	cases := []struct {
		name    string
		grants  []policy.Grant
		model   string
		rule    string
		pattern string
	}{
		{name: "no grant", model: "claude-opus-5-5"},
		{name: "a grant by pattern", grants: []policy.Grant{wide}, model: "claude-opus-5-5", rule: "a.sigil:4", pattern: "*"},
		{name: "the first pattern of the grant that fits", grants: []policy.Grant{wide}, model: "gpt-6-luna", rule: "a.sigil:4", pattern: "gpt-*"},
		{name: "what the grant leaves out", grants: []policy.Grant{wide}, model: "claude-fable-5-2"},
		{name: "an exception wins inside its own grant", grants: []policy.Grant{wide}, model: "gpt-daybreak-blue"},
		{name: "another rule grants it by name", grants: []policy.Grant{wide, fable}, model: "claude-fable-5-2", rule: "a.sigil:8", pattern: "claude-fable-5-2"},
		{name: "the exception of one rule doesn't undo another", grants: []policy.Grant{fable, wide}, model: "claude-fable-5-2", rule: "a.sigil:8", pattern: "claude-fable-5-2"},
		{name: "the first grant in order counts", grants: []policy.Grant{claude, wide}, model: "claude-opus-5-5", rule: "a.sigil:12", pattern: "claude-*"},
		{name: "a later grant covers what an earlier one leaves out", grants: []policy.Grant{wide, claude}, model: "claude-fable-5-2", rule: "a.sigil:12", pattern: "claude-*"},
		{name: "left out by every grant", grants: []policy.Grant{wide, claude}, model: "claude-fable-5-1"},
		{name: "a name that only looks close", grants: []policy.Grant{fable}, model: "claude-fable-5-20"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			granted := access.For(tc.grants)

			grant, allowed := granted.Grant(tc.model)
			if grant.Rule != tc.rule || allowed != (tc.rule != "") || granted.Allows(tc.model) != allowed {
				t.Errorf("Grant = %q, %t, want %q", grant.Rule, allowed, tc.rule)
			}

			if got := access.Pattern(grant, tc.model); got != tc.pattern {
				t.Errorf("Pattern = %q, want %q", got, tc.pattern)
			}

			if allowed && !access.Covers(grant, tc.model) {
				t.Error("the grant that was returned doesn't cover the model")
			}
		})
	}
}
