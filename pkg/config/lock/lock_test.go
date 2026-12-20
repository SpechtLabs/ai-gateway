package lock_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/config/lock"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
)

// What a model can do comes from the providers through the lock file. The
// configuration wins, and a model the lock says nothing about keeps its
// reasoning effort.
func TestCapabilitiesComeFromTheLock(t *testing.T) {
	t.Parallel()

	yes, no := true, false

	cases := []struct {
		name        string
		configured  config.Capabilities
		locked      config.Capabilities
		wantReasons bool
		wantVision  *bool
	}{
		{name: "the lock says it doesn't reason", locked: config.Capabilities{Reasoning: &no, Vision: &yes}, wantReasons: false, wantVision: &yes},
		{name: "the lock says it reasons", locked: config.Capabilities{Reasoning: &yes, Vision: &no}, wantReasons: true, wantVision: &no},
		{name: "the lock says nothing", wantReasons: true},
		{name: "the configuration wins", configured: config.Capabilities{Reasoning: &yes, Vision: &no}, locked: config.Capabilities{Reasoning: &no, Vision: &yes}, wantReasons: true, wantVision: &no},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			settings := &config.Config{Models: []config.Model{{Name: "llama-4"}}, Upstreams: map[string]config.Upstream{
				"a": {Models: []config.UpstreamModel{{Model: "llama-4", Capabilities: tc.configured}}},
			}}

			file := &lock.File{Upstreams: map[string][]lock.Model{"a": {{Model: "llama-4", ID: "llama-4", Capabilities: tc.locked}}}}
			file.Apply(settings)

			entry := settings.Upstreams["a"].Models[0]
			if got := known.Reasons(entry); got != tc.wantReasons {
				t.Errorf("reasons = %v, want %v", got, tc.wantReasons)
			}

			got := known.AbilitiesOf(entry).Vision
			if (got == nil) != (tc.wantVision == nil) || (got != nil && *got != *tc.wantVision) {
				t.Errorf("vision = %v, want %v", got, tc.wantVision)
			}
		})
	}
}
