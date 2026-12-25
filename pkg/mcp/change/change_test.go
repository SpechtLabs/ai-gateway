package change_test

import (
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/change"
	"github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

// A replica hears what is announced after it started to listen, once,
// and goes on after Redis was away.
func TestNewsReachesAReplica(t *testing.T) {
	t.Parallel()

	feed := &mocks.Feed{}
	announcer := change.NewAnnouncer(feed)

	var heard []change.Change

	watcher := change.NewWatcher(feed, func(changed change.Change) { heard = append(heard, changed) })

	steps := []struct {
		name     string
		announce []change.Change
		junk     string
		failure  bool
		want     []change.Change
	}{
		{name: "what was announced before it listened is not for it", announce: []change.Change{{Server: "early", User: "corp:eva"}}},
		{name: "a change for one person", announce: []change.Change{{Server: "github", User: "corp:eva"}}, want: []change.Change{{Server: "github", User: "corp:eva"}}},
		{name: "nothing new", want: nil},
		{name: "news nobody understands is left out", junk: `{"kind":"other"}`, announce: []change.Change{{Server: "wiki"}}, want: []change.Change{{Server: "wiki"}}},
		{name: "while Redis is away nothing comes", announce: []change.Change{{Server: "docs"}}, failure: true},
		{name: "and afterwards what was missed", want: []change.Change{{Server: "docs"}}},
	}

	for index, step := range steps {
		if step.junk != "" {
			_ = feed.Announce(t.Context(), []byte(step.junk))
		}

		for _, changed := range step.announce {
			if announceErr := announcer.Tools(t.Context(), changed.User, changed.Server); announceErr != nil {
				t.Fatalf("%s: Tools() = %v", step.name, announceErr)
			}
		}

		heard = nil

		if step.failure {
			feed.Failure = humane.New("Redis is away.", "Wait.")
		}

		pollErr := watcher.Poll(t.Context())
		feed.Failure = nil

		if (pollErr != nil) != step.failure {
			t.Fatalf("%s: Poll() = %v", step.name, pollErr)
		}

		if len(heard) != len(step.want) || (len(heard) > 0 && heard[0] != step.want[0]) {
			t.Errorf("step %d, %s: heard %v, want %v", index, step.name, heard, step.want)
		}
	}
}
