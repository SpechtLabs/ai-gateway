package budget_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/metering/budget"
)

func TestCurrent(t *testing.T) {
	t.Parallel()

	cases := []struct{ name, every, start, zone, now, wantStart, wantEnd string }{
		{"week", "week", "monday", "Europe/Berlin", "2026-12-17T10:00:00Z", "2026-12-13T23:00:00Z", "2026-12-20T23:00:00Z"},
		{"week on its first second", "week", "monday", "Europe/Berlin", "2026-12-13T23:00:00Z", "2026-12-13T23:00:00Z", "2026-12-20T23:00:00Z"},
		{"week just before", "week", "monday", "Europe/Berlin", "2026-12-13T22:59:59Z", "2026-12-06T23:00:00Z", "2026-12-13T23:00:00Z"},
		{"week from sunday", "week", "sunday", "", "2026-12-17T10:00:00Z", "2026-12-13T00:00:00Z", "2026-12-20T00:00:00Z"},
		{"day with 23 hours", "day", "", "Europe/Berlin", "2026-03-29T10:00:00Z", "2026-03-28T23:00:00Z", "2026-03-29T22:00:00Z"},
		{"month", "month", "", "", "2026-12-31T23:59:59Z", "2026-12-01T00:00:00Z", "2027-01-01T00:00:00Z"},
		{"hour", "hour", "", "Asia/Kolkata", "2026-12-17T10:45:00Z", "2026-12-17T10:00:00Z", "2026-12-17T11:00:00Z"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			now, _ := time.Parse(time.RFC3339, tc.now)

			got := budget.Current(config.Window{Every: tc.every, Start: tc.start, Timezone: tc.zone}, now)
			if start, end := got.Start.UTC().Format(time.RFC3339), got.End.UTC().Format(time.RFC3339); start != tc.wantStart || end != tc.wantEnd {
				t.Errorf("period = %s to %s, want %s to %s", start, end, tc.wantStart, tc.wantEnd)
			}
		})
	}
}

func budgets() []config.Budget {
	week := config.Window{Type: config.WindowFixed, Every: "week", Start: "monday"}

	return []config.Budget{
		{Name: "weekly", Window: week, Default: &config.Limit{Dollars: 150}},
		{Name: "fable", Models: []string{"claude-fable-*", "gpt-daybreak-blue"}, Window: week},
	}
}

// rules give groups and single people their limits.
const rules = `policy test.budget: GatewayBudget@1

when "engineering" in user.groups {
  limit(reason: engineering_plan, budget: "weekly", dollars: 600)
  limit(reason: engineering_plan, budget: "fable", dollars: 40)
}

when "ci" in user.groups {
  unlimited(reason: pipelines, budget: "weekly")
}

when "intern" in user.groups {
  limit(reason: interns, budget: "weekly", dollars: 5)
}

when user.name == "vip@example.com" {
  limit(reason: her_own, budget: "weekly", dollars: 5000)
}
`

func TestFor(t *testing.T) {
	t.Parallel()

	book := budget.New(budgets())

	limits, parseErr := budget.ParseLimits([]byte("user,budget,limit\nCSV@example.com,weekly,20\nentra:7,weekly,unlimited\n"), budgets())
	if parseErr != nil {
		t.Fatal(parseErr.Display())
	}

	book.SetLimits(limits)

	set := policytest.Set(t, rules)

	cases := []struct {
		name, id, signIn, groups, model string
		want                            []float64 // -1 is unlimited
	}{
		{name: "default", id: "entra:1", model: "claude-fable-5-2", want: []float64{150}},
		{name: "group", id: "entra:1", groups: "engineering", model: "gpt-6", want: []float64{600}},
		{name: "two budgets", id: "entra:1", groups: "engineering", model: "claude-fable-5-2", want: []float64{600, 40}},
		{name: "a budget counts a model by its exact name", id: "entra:1", groups: "engineering", model: "gpt-daybreak-blue", want: []float64{600, 40}},
		{name: "and not a model that only starts like it", id: "entra:1", groups: "engineering", model: "gpt-daybreak-blue-2", want: []float64{600}},
		{name: "highest group", id: "entra:1", groups: "intern,engineering", model: "x", want: []float64{600}},
		{name: "group below the default", id: "entra:1", groups: "intern", model: "x", want: []float64{5}},
		{name: "unlimited group", id: "entra:1", groups: "ci,intern", model: "x", want: []float64{-1}},
		// Of the rules that match, the highest limit counts.
		{name: "a rule for one person, by name", id: "entra:1", signIn: "VIP@example.com", groups: "intern", model: "x", want: []float64{5000}},
		{name: "unlimited beats an amount", id: "entra:1", signIn: "VIP@example.com", groups: "ci", model: "x", want: []float64{-1}},
		// The file comes before every rule, also with a lower limit.
		{name: "file by name", id: "entra:1", signIn: "csv@example.com", groups: "engineering", model: "x", want: []float64{20}},
		{name: "file by full ID", id: "entra:7", model: "x", want: []float64{-1}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			principal := identity.Principal{ID: tc.id, Name: tc.signIn, Groups: strings.Split(tc.groups, ",")}

			ruled, ruleErr := set.Budgets(t.Context(), policy.BudgetInput{User: policy.UserOf(principal)})
			if ruleErr != nil {
				t.Fatal(ruleErr.Display())
			}

			got := book.For(principal, ruled, tc.model, time.Now())
			if len(got) != len(tc.want) {
				t.Fatalf("%d budgets, want %d: %+v", len(got), len(tc.want), got)
			}

			for index, want := range tc.want {
				if got[index].Unlimited != (want < 0) || (want >= 0 && got[index].Limit.Dollars() != want) {
					t.Errorf("budget %s = %v (unlimited %t), want %v", got[index].Name, got[index].Limit.Dollars(), got[index].Unlimited, want)
				}
			}
		})
	}
}

func TestParseLimitsRefuses(t *testing.T) {
	t.Parallel()

	for name, content := range map[string]string{
		"no header":      "a@example.com,weekly,5\n",
		"unknown budget": "user,budget,limit\na@example.com,monthly,5\n",
		"not a number":   "user,budget,limit\na@example.com,weekly,five\n",
		"negative":       "user,budget,limit\na@example.com,weekly,-5\n",
		"twice":          "user,budget,limit\na@example.com,weekly,5\nA@example.com,weekly,6\n",
		"missing column": "user,budget,limit\na@example.com,weekly\n",
	} {
		if _, parseErr := budget.ParseLimits([]byte(content), budgets()); parseErr == nil {
			t.Errorf("%s: the file was accepted", name)
		}
	}
}

// Whoever shows budgets asks the policies that are current at that moment,
// and falls back to the defaults when they can't be evaluated.
func TestRuled(t *testing.T) {
	t.Parallel()

	engine := policytest.Engine(t, rules)
	book := budget.New(budgets())
	engineer := identity.Principal{ID: "test:eva", Groups: []string{"engineering"}}
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

	weekly := func(ruled *budget.Ruled) string {
		for _, applied := range ruled.All(t.Context(), engineer, now) {
			if applied.Name == "weekly" {
				return strconv.FormatInt(int64(applied.Limit)/1_000_000, 10) + " " + applied.Rule
			}
		}

		return ""
	}

	if got := weekly(budget.NewRuled(book, engine)); got != "600 a.sigil:4" {
		t.Errorf("the limit of an engineer = %q", got)
	}

	engine.Use(policytest.Set(t, strings.Replace(rules, "dollars: 600", "dollars: 700", 1)))

	if got := weekly(budget.NewRuled(book, engine)); got != "700 a.sigil:4" {
		t.Errorf("the limit after the rule changed = %q", got)
	}

	if got := weekly(budget.NewRuled(book, nil)); got != "150 " {
		t.Errorf("the limit without rules = %q, want the default", got)
	}
}
