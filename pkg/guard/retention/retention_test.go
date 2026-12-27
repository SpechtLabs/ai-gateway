package retention_test

import (
	"slices"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
)

const rules = `policy test.models: GatewayModel@1

match model.name {
  like "*-fable-*" => route(reason: must_not_be_stored, via: [Step(upstream: "a")], retention: none)
  like "*" => route(reason: every_model, via: [Step(upstream: "a")])
}

when "legal" in user.groups {
  require(reason: legal_hold, retention: efs)
}

when "eu-only" in user.groups {
  require(reason: eu_contract, residency: "eu")
}

when model.name == "fable" {
  require(reason: checked_with_the_provider, retention: none, allow: ["future_field", "new_tool_*"])
}

when model.name == "opus" {
  require(reason: must_not_be_stored, retention: none)
}
`

// plans returns the plan of each model for a person.
func plans(t *testing.T, groups []string, models ...string) []policy.Plan {
	t.Helper()

	set := policytest.Set(t, rules)
	found := make([]policy.Plan, 0, len(models))

	for _, model := range models {
		plan, planErr := set.Model(t.Context(), policy.User{Groups: groups}, model, func(string) []string { return nil })
		if planErr != nil {
			t.Fatal(planErr.Display())
		}

		found = append(found, plan)
	}

	return found
}

func TestRequire(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		groups        []string
		models        []string
		want          retention.Level
		wantResidency int
	}{
		{name: "no rule", models: []string{"claude-opus-5-5"}, want: retention.LevelStandard},
		{name: "by model", models: []string{"claude-fable-5-2"}, want: retention.LevelNone},
		{name: "by a further model", models: []string{"claude-opus-5-5", "claude-fable-5-2"}, want: retention.LevelNone},
		{name: "by group", groups: []string{"legal"}, models: []string{"claude-opus-5-5"}, want: retention.LevelEFS},
		{name: "the strictest wins", groups: []string{"legal", "eu-only"}, models: []string{"claude-fable-5-2", "claude-opus-5-5"}, want: retention.LevelNone, wantResidency: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := retention.Require(plans(t, tc.groups, tc.models...)...)
			if got.Retention != tc.want || len(got.Residency) != tc.wantResidency {
				t.Errorf("requirement = %+v, want %s and %d residencies", got, tc.want, tc.wantResidency)
			}
		})
	}
}

func TestGate(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	gate := retention.NewGate(map[string]string{"a": "global", "b": "eu"}, retention.WithClock(func() time.Time { return now }))
	none := retention.Requirement{Retention: retention.LevelNone}

	if _, reason := gate.Clear("a", none); reason == "" {
		t.Fatal("an upstream without a proof was cleared")
	}

	gate.Update([]retention.Proof{{Upstream: "a", Level: retention.LevelNone, CheckedAt: now}, {Upstream: "b", Level: retention.LevelEFS, CheckedAt: now}})

	clearance, reason := gate.Clear("a", none)
	if reason != "" || !gate.StillValid(clearance) {
		t.Fatalf("a proven upstream was refused: %s", reason)
	}

	if _, reason := gate.Clear("b", none); reason == "" {
		t.Error("EFS passed as no retention")
	}

	if _, reason := gate.Clear("a", retention.Requirement{Retention: retention.LevelStandard, Residency: []string{"eu"}}); reason == "" {
		t.Error("a global upstream passed as European")
	}

	if gate.StillValid(retention.Clearance{}) {
		t.Error("an empty clearance is valid")
	}

	now = now.Add(retention.MaxProofAge + time.Second)

	if gate.StillValid(clearance) {
		t.Error("the clearance outlived its proof")
	}
}

// Under zero data retention a field the gateway doesn't know is refused,
// until a rule that applies allows it.
func TestUnknown(t *testing.T) {
	t.Parallel()

	names := []string{"future_field", "new_tool_20270101", "other_field"}

	tests := []struct {
		name  string
		model string
		want  []string
	}{
		{name: "allowed by the rule of the model", model: "fable", want: []string{"other_field"}},
		{name: "another model's rule allows nothing", model: "opus", want: names},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := retention.Require(plans(t, nil, tc.model)...).Unknown(names)
			if !slices.Equal(got, tc.want) {
				t.Errorf("unknown = %v, want %v", got, tc.want)
			}
		})
	}
}
