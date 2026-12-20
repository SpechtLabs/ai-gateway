package retention_test

import (
	"slices"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

func TestRequire(t *testing.T) {
	t.Parallel()

	policies := []config.DataPolicy{
		{Models: []string{"*-fable-*"}, Retention: "none"},
		{Groups: []string{"legal"}, Retention: "efs"},
		{Groups: []string{"eu-only"}, Residency: "eu"},
	}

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
		{name: "the strictest wins", groups: []string{"legal", "eu-only"}, models: []string{"claude-fable-5-2"}, want: retention.LevelNone, wantResidency: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := retention.Require(policies, identity.Principal{Groups: tc.groups}, tc.models)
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
// until a data policy that applies allows it.
func TestUnknown(t *testing.T) {
	t.Parallel()

	policies := []config.DataPolicy{
		{Models: []string{"fable"}, Retention: config.RetentionNone, Allow: []string{"future_field", "new_tool_*"}},
		{Models: []string{"opus"}, Retention: config.RetentionNone},
	}
	names := []string{"future_field", "new_tool_20270101", "other_field"}

	tests := []struct {
		name  string
		model string
		want  []string
	}{
		{name: "allowed by the policy of the model", model: "fable", want: []string{"other_field"}},
		{name: "another model's policy allows nothing", model: "opus", want: names},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := retention.Require(policies, identity.Principal{}, []string{tc.model}).Unknown(names)
			if !slices.Equal(got, tc.want) {
				t.Errorf("unknown = %v, want %v", got, tc.want)
			}
		})
	}
}
