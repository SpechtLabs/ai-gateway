package connect_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/credential/google"
	"github.com/spechtlabs/ai-gateway/pkg/credential/resolver"
	"github.com/spechtlabs/ai-gateway/pkg/provider/connect"
)

func newConnector(development bool) *connect.Connector {
	account := google.New()
	lookup := func(name string) (string, bool) { return "key", name == "KEY" }

	return connect.New(resolver.New(lookup, account), account, development)
}

// Every type of the configuration gets a client. A prover that is missing
// means that the upstream never counts as keeping nothing.
func TestConnect(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		upstream    config.Upstream
		wantSources int
		wantProver  bool
		wantErr     bool
	}{
		{name: "mock", upstream: config.Upstream{Type: config.UpstreamMock, BaseURL: "http://mock"}, wantProver: true},
		{name: "bedrock", upstream: config.Upstream{Type: config.UpstreamBedrock, Region: "eu-central-1", Role: "arn:aws:iam::1:role/x"}, wantProver: true},
		{name: "foundry", upstream: config.Upstream{Type: config.UpstreamFoundry, Resource: "r", Subscription: "s", ResourceGroup: "g", TenantID: "t", ClientID: "c"}, wantSources: 1, wantProver: true},
		{name: "foundry without its account", upstream: config.Upstream{Type: config.UpstreamFoundry, Resource: "r", TenantID: "t", ClientID: "c"}, wantSources: 1},
		{name: "foundry with a key", upstream: config.Upstream{Type: config.UpstreamFoundry, Resource: "r", Subscription: "s", ResourceGroup: "g", APIKey: "env://KEY"}, wantSources: 1},
		{name: "anthropic", upstream: config.Upstream{Type: config.UpstreamAnthropic, APIKey: "env://KEY"}, wantSources: 1},
		{name: "anthropic with a workspace", upstream: config.Upstream{Type: config.UpstreamAnthropic, APIKey: "env://KEY", Workspace: "wrkspc_1"}, wantSources: 1, wantProver: true},
		{name: "anthropic as a workload", upstream: config.Upstream{Type: config.UpstreamAnthropic, Workspace: "wrkspc_1", WorkloadIdentity: config.WorkloadIdentity{Organization: "org", Rule: "fdrl_1", Identity: "kubernetes"}}, wantSources: 1, wantProver: true},
		{name: "anthropic with an unknown identity", upstream: config.Upstream{Type: config.UpstreamAnthropic, WorkloadIdentity: config.WorkloadIdentity{Organization: "org", Rule: "fdrl_1", Identity: "env://TOKEN"}}, wantErr: true},
		{name: "vercel", upstream: config.Upstream{Type: config.UpstreamVercel, APIKey: "env://KEY"}, wantSources: 1, wantProver: true},
		{name: "oracle", upstream: config.Upstream{Type: config.UpstreamOracle, APIKey: "env://KEY", Region: "eu-frankfurt-1"}, wantSources: 1},
		{name: "oracle with a signature", upstream: config.Upstream{Type: config.UpstreamOracle, Region: "eu-frankfurt-1", Signing: config.Signing{Tenancy: "t", User: "u", Fingerprint: "f", PrivateKey: "env://KEY"}}, wantSources: 1},
		{name: "a bad reference", upstream: config.Upstream{Type: config.UpstreamAnthropic, APIKey: "sk-plain-text"}, wantErr: true},
		{name: "unknown", upstream: config.Upstream{Type: "acme"}, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			client, sources, connectErr := newConnector(false).Provider(tc.upstream)
			if (connectErr != nil) != tc.wantErr || (client == nil) != tc.wantErr || len(sources) != tc.wantSources {
				t.Fatalf("Provider() = %T, %d sources, %v", client, len(sources), connectErr)
			}

			if tc.wantErr {
				return
			}

			prover, proverErr := newConnector(false).Prover(tc.upstream)
			if proverErr != nil || (prover != nil) != tc.wantProver {
				t.Errorf("Prover() = %T, %v", prover, proverErr)
			}
		})
	}
}
