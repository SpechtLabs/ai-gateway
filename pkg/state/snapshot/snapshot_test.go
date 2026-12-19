package snapshot_test

import (
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/state/snapshot"
)

func TestRefresh(t *testing.T) {
	t.Parallel()

	shared := &mocks.Jobs{}
	watcher := snapshot.New(shared, retention.NewGate(nil), otelzap.New(zap.NewNop()))
	loaded, attempts := "", 0

	watcher.Require(state.DocumentPolicies, func(content []byte) humane.Error {
		attempts++

		if string(content) == "broken" {
			return humane.New("The policies are broken.")
		}

		loaded = string(content)

		return nil
	})

	steps := []struct {
		name         string
		publish      string
		wantLoaded   string
		wantAttempts int
		wantInformed bool
	}{
		// Without its policies, a replica would let everything through.
		{name: "nothing is published yet"},
		{name: "a first version", publish: "one", wantLoaded: "one", wantAttempts: 1, wantInformed: true},
		{name: "no change", wantLoaded: "one", wantAttempts: 1, wantInformed: true},
		{name: "a broken version", publish: "broken", wantLoaded: "one", wantAttempts: 2, wantInformed: true},
		{name: "the broken one again", wantLoaded: "one", wantAttempts: 2, wantInformed: true},
		{name: "a repaired version", publish: "two", wantLoaded: "two", wantAttempts: 3, wantInformed: true},
	}

	for _, step := range steps {
		if step.publish != "" {
			_ = shared.Publish(t.Context(), state.Document{Name: state.DocumentPolicies, Version: step.publish, Content: []byte(step.publish)})
		}

		if refreshErr := watcher.Refresh(t.Context()); refreshErr != nil {
			t.Fatalf("%s: %v", step.name, refreshErr)
		}

		if loaded != step.wantLoaded || attempts != step.wantAttempts || watcher.Informed() != step.wantInformed {
			t.Errorf("%s: loaded %q after %d attempts, informed %v", step.name, loaded, attempts, watcher.Informed())
		}
	}
}

func TestRefreshUpdatesProofs(t *testing.T) {
	t.Parallel()

	shared, gate := &mocks.Jobs{}, retention.NewGate(nil)
	watcher := snapshot.New(shared, gate, otelzap.New(zap.NewNop()))
	required := retention.Requirement{Retention: retention.LevelNone}

	if _, reason := gate.Clear("bedrock", required); reason == "" {
		t.Fatal("cleared without a proof")
	}

	_ = shared.PublishProof(t.Context(), retention.Proof{Upstream: "bedrock", Level: retention.LevelNone, Source: "test", CheckedAt: time.Now()})

	if refreshErr := watcher.Refresh(t.Context()); refreshErr != nil {
		t.Fatal(refreshErr)
	}

	if _, reason := gate.Clear("bedrock", required); reason != "" {
		t.Errorf("not cleared with a proof: %s", reason)
	}
}
