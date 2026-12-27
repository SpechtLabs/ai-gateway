package route_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/routing/route"
)

func table() *route.Table {
	limited := config.UpstreamModel{Model: "sol", ID: "b-sol", Quota: config.ModelQuota{TokensPerMinute: 1000}}

	return route.New(map[string]config.Upstream{
		"bedrock": {Quota: config.Quota{Source: "auto", NewSessionsUntil: 80, RunningSessionsUntil: 90}, Models: []config.UpstreamModel{limited}},
		"foundry": {Models: []config.UpstreamModel{{Model: "sol", ID: "f-sol"}, {Model: "luna", ID: "f-luna"}}},
	})
}

// The steps of a rule give the order, and a step's share replaces the one
// of the upstream. An upstream that doesn't list the model is left out.
func TestCandidates(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		model string
		steps []policy.Step
		// want is `upstream model-id new/running`, with the shares of the
		// quota in percent, or `-` without a quota.
		want string
	}{
		{name: "no steps"},
		{
			name: "the order of the rule", model: "sol",
			steps: []policy.Step{{Upstream: "foundry"}, {Upstream: "bedrock"}}, want: "foundry f-sol -, bedrock b-sol 80/90",
		},
		{
			name: "the rule's share", model: "sol",
			steps: []policy.Step{{Upstream: "bedrock", Until: new(int64(50))}, {Upstream: "foundry"}}, want: "bedrock b-sol 50/90, foundry f-sol -",
		},
		{
			// Running sessions never get less room than new ones.
			name: "a share above the one for running sessions", model: "sol",
			steps: []policy.Step{{Upstream: "bedrock", Until: new(int64(97))}}, want: "bedrock b-sol 97/97",
		},
		{
			name: "a share out of range", model: "sol",
			steps: []policy.Step{{Upstream: "bedrock", Until: new(int64(250))}}, want: "bedrock b-sol 100/100",
		},
		{
			name: "a share for an upstream without a quota does nothing", model: "sol",
			steps: []policy.Step{{Upstream: "foundry", Until: new(int64(50))}}, want: "foundry f-sol -",
		},
		{
			name: "an upstream that doesn't list the model, and one nobody configured", model: "luna",
			steps: []policy.Step{{Upstream: "bedrock"}, {Upstream: "nowhere"}, {Upstream: "foundry"}}, want: "foundry f-luna -",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			routes := table()

			var got []string

			for _, target := range routes.Candidates(tc.model, tc.steps) {
				quota := "-"
				if target.Quota != nil {
					quota = fmt.Sprintf("%.0f/%.0f", target.Quota.NewUntil*100, target.Quota.RunningUntil*100)
				}

				got = append(got, target.Upstream+" "+target.ModelID+" "+quota)
			}

			if strings.Join(got, ", ") != tc.want {
				t.Errorf("candidates = %v, want %s", got, tc.want)
			}

			// A rule's share is for one request. The table keeps its own.
			if kept, _ := routes.Get("bedrock", "sol"); kept.Quota.NewUntil != 0.8 {
				t.Errorf("the table's own share changed to %v", kept.Quota.NewUntil)
			}
		})
	}
}
