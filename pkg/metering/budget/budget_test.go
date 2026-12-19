package budget_test

import (
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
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
		{Name: "weekly", Window: week, Default: &config.Limit{Dollars: 150}, Limits: []config.BudgetLimit{
			{Group: "engineering", Limit: config.Limit{Dollars: 600}}, {Group: "ci", Limit: config.Limit{Unlimited: true}}, {Group: "intern", Limit: config.Limit{Dollars: 5}},
			{User: "vip@example.com", Limit: config.Limit{Dollars: 5000}}, {User: "o1", Limit: config.Limit{Dollars: 1}},
		}},
		{Name: "fable", Models: "fable", Window: week, Limits: []config.BudgetLimit{{Group: "engineering", Limit: config.Limit{Dollars: 40}}}},
	}
}

func TestFor(t *testing.T) {
	t.Parallel()

	book := budget.New(budgets(), map[string][]string{"fable": {"claude-fable-*"}})

	limits, parseErr := budget.ParseLimits([]byte("user,budget,limit\nCSV@example.com,weekly,20\nentra:7,weekly,unlimited\n"), budgets())
	if parseErr != nil {
		t.Fatal(parseErr.Display())
	}

	book.SetLimits(limits)

	cases := []struct {
		name, id, signIn, groups, model string
		want                            []float64 // -1 is unlimited
	}{
		{name: "default", id: "entra:1", model: "claude-fable-5-2", want: []float64{150}},
		{name: "group", id: "entra:1", groups: "engineering", model: "gpt-6", want: []float64{600}},
		{name: "two budgets", id: "entra:1", groups: "engineering", model: "claude-fable-5-2", want: []float64{600, 40}},
		{name: "highest group", id: "entra:1", groups: "intern,engineering", model: "x", want: []float64{600}},
		{name: "group below the default", id: "entra:1", groups: "intern", model: "x", want: []float64{5}},
		{name: "unlimited group", id: "entra:1", groups: "ci,intern", model: "x", want: []float64{-1}},
		{name: "own limit by name", id: "entra:1", signIn: "VIP@example.com", groups: "ci", model: "x", want: []float64{5000}},
		{name: "own limit by ID, lower than the group", id: "entra:o1", groups: "engineering", model: "x", want: []float64{1}},
		{name: "file by name", id: "entra:1", signIn: "csv@example.com", groups: "engineering", model: "x", want: []float64{20}},
		{name: "file by full ID", id: "entra:7", model: "x", want: []float64{-1}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			principal := identity.Principal{ID: tc.id, Name: tc.signIn, Groups: strings.Split(tc.groups, ",")}

			got := book.For(principal, tc.model, time.Now())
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
		"no header":          "a@example.com,weekly,5\n",
		"unknown budget":     "user,budget,limit\na@example.com,monthly,5\n",
		"not a number":       "user,budget,limit\na@example.com,weekly,five\n",
		"negative":           "user,budget,limit\na@example.com,weekly,-5\n",
		"twice":              "user,budget,limit\na@example.com,weekly,5\nA@example.com,weekly,6\n",
		"also in the config": "user,budget,limit\nVIP@example.com,weekly,5\n",
		"missing column":     "user,budget,limit\na@example.com,weekly\n",
	} {
		if _, parseErr := budget.ParseLimits([]byte(content), budgets()); parseErr == nil {
			t.Errorf("%s: the file was accepted", name)
		}
	}
}
