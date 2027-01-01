package config_test

import (
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

// An Anthropic upstream logs in one way: with a key or as a workload.
func TestAnthropicLogin(t *testing.T) {
	t.Parallel()

	whole := config.WorkloadIdentity{Organization: "00000000-0000-0000-0000-000000000000", Rule: "fdrl_1", ServiceAccount: "svac_1", Identity: "kubernetes"}

	with := func(change func(*config.WorkloadIdentity)) config.WorkloadIdentity {
		changed := whole
		change(&changed)

		return changed
	}

	cases := []struct {
		name     string
		kind     config.UpstreamType
		apiKey   string
		identity config.WorkloadIdentity
		want     string
	}{
		{name: "key", apiKey: "env://ANTHROPIC_API_KEY"},
		{name: "workload", identity: whole},
		{name: "a Google service account", identity: with(func(identity *config.WorkloadIdentity) { identity.Identity = "google" })},
		{name: "a SPIFFE workload", identity: with(func(identity *config.WorkloadIdentity) { identity.Identity = "spiffe" })},
		{name: "a token file", identity: with(func(identity *config.WorkloadIdentity) {
			identity.Identity = "file:///var/run/secrets/anthropic.com/token"
		})},
		{name: "the rule chooses the service account", identity: with(func(identity *config.WorkloadIdentity) { identity.ServiceAccount = "" })},
		{name: "neither", want: "Set `apiKey` of upstream \"claude\""},
		{name: "both", apiKey: "env://ANTHROPIC_API_KEY", identity: whole, want: "Remove `apiKey` or `workloadIdentity`"},
		{name: "no organization", identity: with(func(identity *config.WorkloadIdentity) { identity.Organization = "" }), want: "Set `workloadIdentity.organization`"},
		{name: "no rule", identity: with(func(identity *config.WorkloadIdentity) { identity.Rule = "" }), want: "Set `workloadIdentity.rule`"},
		{name: "a service account in the rule's place", identity: with(func(identity *config.WorkloadIdentity) { identity.Rule = "svac_1" }), want: "starts with `fdrl_`"},
		{name: "a rule in the service account's place", identity: with(func(identity *config.WorkloadIdentity) { identity.ServiceAccount = "fdrl_1" }), want: "starts with `svac_`"},
		{name: "no identity", identity: with(func(identity *config.WorkloadIdentity) { identity.Identity = "" }), want: "Set `workloadIdentity.identity`"},
		{name: "a token in the configuration", identity: with(func(identity *config.WorkloadIdentity) { identity.Identity = "env://TOKEN" }), want: "Set `workloadIdentity.identity`"},
		{name: "a relative file", identity: with(func(identity *config.WorkloadIdentity) { identity.Identity = "file://token" }), want: "Set `workloadIdentity.identity`"},
		{name: "another provider", kind: config.UpstreamVercel, apiKey: "env://KEY", identity: whole, want: "Remove `workloadIdentity` of upstream \"claude\""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			kind := tc.kind
			if kind == "" {
				kind = config.UpstreamAnthropic
			}

			settings := &config.Config{Upstreams: map[string]config.Upstream{"claude": {Type: kind, APIKey: tc.apiKey, WorkloadIdentity: tc.identity}}}

			problems := ""
			if validateErr := settings.Validate(); validateErr != nil {
				problems = validateErr.Display()
			}

			// Other parts of this small configuration are incomplete too.
			if mentions := strings.Contains(problems, "workloadIdentity") || strings.Contains(problems, "`apiKey`"); mentions != (tc.want != "") || !strings.Contains(problems, tc.want) {
				t.Errorf("problems = %s\nwant %q", problems, tc.want)
			}
		})
	}
}
