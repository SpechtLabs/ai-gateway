package config_test

import (
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

// With several issuers, a rule for a user has to say whose user it is.
func TestUsersWithoutAnIssuer(t *testing.T) {
	t.Parallel()

	one, two := config.Issuer{Name: "entra"}, config.Issuer{Name: "github-actions"}
	rules := func(user string) (config.ModelAccess, []config.Budget) {
		return config.ModelAccess{Grants: []config.Grant{{Group: "engineering"}, {User: user}}},
			[]config.Budget{{Name: "weekly", Limits: []config.BudgetLimit{{Group: "engineering"}, {User: user}}}}
	}

	cases := []struct {
		name    string
		issuers []config.Issuer
		user    string
		want    []string
	}{
		{name: "one issuer", issuers: []config.Issuer{one}, user: "ada@example.com"},
		{name: "a name at two issuers", issuers: []config.Issuer{one, two}, user: "ada@example.com", want: []string{`modelAccess.grants: the user "ada@example.com"`, `budgets.weekly: the user "ada@example.com"`}},
		{name: "an ID without its issuer", issuers: []config.Issuer{one, two}, user: "example-org/code-review", want: []string{"modelAccess.grants: ", "budgets.weekly: "}},
		{name: "a colon that is no issuer", issuers: []config.Issuer{one, two}, user: "repo:example-org", want: []string{"modelAccess.grants: ", "budgets.weekly: "}},
		{name: "a whole ID", issuers: []config.Issuer{one, two}, user: "github-actions:example-org/code-review"},
		{name: "only groups", issuers: []config.Issuer{one, two}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			settings := &config.Config{Auth: config.Auth{Issuers: tc.issuers}}
			settings.ModelAccess, settings.Budgets = rules(tc.user)

			got := settings.Warnings()
			if len(got) != len(tc.want) {
				t.Fatalf("warnings = %q, want %d", got, len(tc.want))
			}

			for place, want := range tc.want {
				if !strings.HasPrefix(got[place], want) {
					t.Errorf("warning = %q, want %q", got[place], want)
				}
			}
		})
	}
}
