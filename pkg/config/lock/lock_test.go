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

// A bundle comes apart into the same bytes it was made of, and only the
// lock file's own header separates the two.
func TestBundle(t *testing.T) {
	t.Parallel()

	written, encodeErr := (&lock.File{Upstreams: map[string][]lock.Model{"a": {{Model: "llama-4", ID: "meta.llama-4"}}}}).Encode()
	if encodeErr != nil {
		t.Fatal(encodeErr.Display())
	}

	cases := []struct {
		name          string
		configuration string
		locked        []byte
		want          string
	}{
		{name: "both", configuration: "server: {}\n", locked: written, want: "server: {}\n"},
		{name: "no newline at the end", configuration: "server: {}", locked: written, want: "server: {}\n"},
		{name: "a separator of its own", configuration: "---\nserver: {}\n---\n", locked: written, want: "---\nserver: {}\n---\n"},
		{name: "no lock file", configuration: "server: {}\n---\nother: 1\n", want: "server: {}\n---\nother: 1\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			configuration, locked := lock.Split(lock.Bundle([]byte(tc.configuration), tc.locked))
			if string(configuration) != tc.want {
				t.Errorf("configuration = %q, want %q", configuration, tc.want)
			}

			if string(locked) != string(tc.locked) {
				t.Errorf("lock file = %q, want %q", locked, tc.locked)
			}
		})
	}
}
