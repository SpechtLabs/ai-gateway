package usage

import (
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
)

func TestStatusLine(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.December, 18, 9, 0, 0, 0, time.UTC)
	at := func(later time.Duration) *time.Time {
		moment := now.Add(later)

		return &moment
	}

	cases := []struct {
		name    string
		budgets []v1alpha1.Budget
		want    string
	}{
		{name: "no budget", want: ""},
		{name: "only budgets without a limit", budgets: []v1alpha1.Budget{{Name: "weekly", Unlimited: true, LimitMicros: 5}, {Name: "none"}}, want: ""},
		{name: "the one closest to its limit wins, not the one with most spent", budgets: []v1alpha1.Budget{
			{Name: "weekly", SpentMicros: 40_000_000, LimitMicros: 100_000_000, ResetsAt: at(50 * time.Hour)},
			{Name: "session", SpentMicros: 9_004_999, LimitMicros: 10_000_000, ResetsAt: at(200 * time.Minute)},
		}, want: "$9.00 of $10.00 session, resets in 3h 20m"},
		{name: "days and hours", budgets: []v1alpha1.Budget{{Name: "weekly", SpentMicros: 4_215_000, LimitMicros: 50_000_000, ResetsAt: at(49*time.Hour + 59*time.Minute)}}, want: "$4.22 of $50.00 weekly, resets in 2d 1h"},
		{name: "minutes", budgets: []v1alpha1.Budget{{Name: "session", SpentMicros: 1, LimitMicros: 10_000_000, ResetsAt: at(12*time.Minute + 59*time.Second)}}, want: "$0.00 of $10.00 session, resets in 12m"},
		{name: "the last minute", budgets: []v1alpha1.Budget{{Name: "session", LimitMicros: 10_000_000, ResetsAt: at(time.Second)}}, want: "$0.00 of $10.00 session, resets in under a minute"},
		{name: "a session window that isn't open has no end", budgets: []v1alpha1.Budget{{Name: "session", LimitMicros: 10_000_000}}, want: "$0.00 of $10.00 session"},
		{name: "more than the limit", budgets: []v1alpha1.Budget{{Name: "weekly", SpentMicros: 51_000_000, LimitMicros: 50_000_000, ResetsAt: at(-time.Minute)}}, want: "$51.00 of $50.00 weekly"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := statusLine(tc.budgets, now); got != tc.want {
				t.Errorf("statusLine() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFresh(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.December, 18, 9, 0, 0, 0, time.UTC)
	ended := now.Add(-time.Second)

	cases := []struct {
		name string
		kept keptLine
		want bool
	}{
		{name: "an answer of two minutes ago", kept: keptLine{At: now.Add(-2 * time.Minute)}, want: true},
		{name: "an answer of four minutes ago", kept: keptLine{At: now.Add(-4 * time.Minute)}},
		{name: "a failure of ten seconds ago", kept: keptLine{At: now.Add(-10 * time.Second), Failed: true}, want: true},
		{name: "a failure of a minute ago", kept: keptLine{At: now.Add(-time.Minute), Failed: true}},
		{name: "an answer whose window ended since", kept: keptLine{At: now.Add(-time.Minute), Budgets: []v1alpha1.Budget{{ResetsAt: &ended}}}},
		{name: "an answer from the future, after the clock was set back", kept: keptLine{At: now.Add(time.Hour)}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := tc.kept.fresh(now); got != tc.want {
				t.Errorf("fresh() = %t, want %t", got, tc.want)
			}
		})
	}
}
