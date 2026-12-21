package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

func TestStoredContentSettings(t *testing.T) {
	t.Parallel()

	readers := []string{"content-readers"}

	cases := []struct {
		name    string
		store   config.Store
		readers []string
		// keepRefusals replaces the 30 days of the test. -1 stands for zero.
		keepRefusals time.Duration
		// unsealed leaves the sealing keys out.
		unsealed bool
		// want is a part of the problem. Empty means that these settings
		// are no problem.
		want string
	}{
		{name: "nothing set keeps nothing"},
		{name: "none"},
		{name: "none needs no readers and no times", store: config.Store{Content: "none"}},
		{name: "full with readers", store: config.Store{Content: "full", KeepContent: 72 * time.Hour, MaxContentBytes: 1 << 18}, readers: readers},
		// Redacted content can wait for its readers.
		{name: "redacted without readers", store: config.Store{Content: "redacted", KeepContent: time.Hour, MaxContentBytes: 1000}},
		{name: "full without readers", store: config.Store{Content: "full", KeepContent: time.Hour, MaxContentBytes: 1000}, want: "Set `auth.contentReaders`, or set `store.content` to `none`"},
		{name: "full without a key to seal with", store: config.Store{Content: "full", KeepContent: time.Hour, MaxContentBytes: 1000}, readers: readers, unsealed: true, want: "Set `sealing.keys` and `sealing.active`, or set `store.content` to `none`"},
		{name: "redacted without a key to seal with", store: config.Store{Content: "redacted", KeepContent: time.Hour, MaxContentBytes: 1000}, unsealed: true, want: "Set `sealing.keys` and `sealing.active`, or set `store.content` to `none`"},
		{name: "none needs no key", store: config.Store{Content: "none"}, unsealed: true},
		{name: "a mode nobody knows", store: config.Store{Content: "everything"}, want: "Set `store.content` to one of"},
		{name: "refusal records that never end", keepRefusals: -1, want: "Set `store.keepRefusals` to a duration above zero"},
		{name: "refusal records kept for a negative time", keepRefusals: -time.Hour, want: "Set `store.keepRefusals` to a duration above zero"},
		{name: "content that never ends", store: config.Store{Content: "full", MaxContentBytes: 1000}, readers: readers, want: "stored content has to end"},
		{name: "bodies without a bound", store: config.Store{Content: "full", KeepContent: time.Hour}, readers: readers, want: "Set `store.maxContentBytes` between 1 and"},
		{name: "bodies larger than Redis should hold", store: config.Store{Content: "full", KeepContent: time.Hour, MaxContentBytes: 64 << 20}, readers: readers, want: "Set `store.maxContentBytes` between 1 and"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			settings := &config.Config{Store: tc.store, Auth: config.Auth{ContentReaders: tc.readers}}

			switch tc.keepRefusals {
			case 0:
				settings.Store.KeepRefusals = 30 * 24 * time.Hour
			case -1:
				settings.Store.KeepRefusals = 0
			default:
				settings.Store.KeepRefusals = tc.keepRefusals
			}

			if !tc.unsealed {
				settings.Sealing = config.Sealing{Active: "one", Keys: []config.SealingKey{{ID: "one", Secret: "env://A_KEY"}}}
			}

			problems := ""
			if validateErr := settings.Validate(); validateErr != nil {
				problems = validateErr.Display()
			}

			// Other parts of this small configuration are incomplete too.
			about := strings.Contains(problems, "store.content") || strings.Contains(problems, "store.keepRefusals") || strings.Contains(problems, "store.keepContent") || strings.Contains(problems, "store.maxContentBytes") || strings.Contains(problems, "auth.contentReaders")

			if tc.want == "" && about {
				t.Errorf("Validate() complains about stored content:\n%s", problems)
			}

			if tc.want != "" && !strings.Contains(problems, tc.want) {
				t.Errorf("Validate() = %q, want a problem with %q", problems, tc.want)
			}
		})
	}
}
