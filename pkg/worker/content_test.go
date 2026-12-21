package worker_test

import (
	"context"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/worker"
)

func TestStoreContent(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)

	cases := []struct {
		name string
		mode string
		// kept is how many requests the replicas handed over. Unreadable
		// adds an entry nobody can read.
		kept       int
		unreadable bool
		problem    humane.Error
		wantErr    bool
		wantStored int
		wantLeft   int
	}{
		{name: "nothing waits", mode: config.ContentFull},
		{name: "stores what waits, in more than one step", mode: config.ContentFull, kept: 45, wantStored: 45},
		{name: "stores redacted content too", mode: config.ContentRedacted, kept: 2, wantStored: 2},
		{name: "drops an entry nobody can read", mode: config.ContentFull, kept: 1, unreadable: true, wantStored: 1},
		// A replica with older settings still hands content over.
		{name: "throws away what waits when the setting is off", mode: config.ContentNone, kept: 3},
		{name: "leaves it in Redis while Postgres is away", mode: config.ContentFull, kept: 3, problem: humane.New("Postgres is away.", "Start it."), wantErr: true, wantLeft: 3},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			contents := &statemocks.Contents{}

			for range tc.kept {
				if keepErr := contents.Keep(t.Context(), state.Content{RequestID: "request", User: "entra:eva"}); keepErr != nil {
					t.Fatal(keepErr)
				}
			}

			if tc.unreadable {
				_ = contents.Keep(t.Context(), state.Content{})
			}

			stored := newDatabase()
			stored.Worker.Problem = tc.problem

			settings := &config.Config{Store: config.Store{Content: tc.mode, KeepContent: 72 * time.Hour}}
			jobs := worker.New("worker", &statemocks.Jobs{}, settings, otelzap.New(zap.NewNop()),
				worker.WithDatabase(stored), worker.WithContents(contents), worker.WithClock(func() time.Time { return now }))

			if storeErr := jobs.StoreContent(t.Context()); (storeErr != nil) != tc.wantErr {
				t.Fatalf("StoreContent() = %v, want an error: %v", storeErr, tc.wantErr)
			}

			saved, until := stored.Contents()
			if len(saved) != tc.wantStored {
				t.Errorf("%d contents were stored, want %d", len(saved), tc.wantStored)
			}

			if tc.wantStored > 0 && !until.Equal(now.Add(72*time.Hour)) {
				t.Errorf("the content is kept until %s, want 72 hours from now", until)
			}

			if left, _ := contents.Waiting(t.Context(), 1000); len(left) != tc.wantLeft {
				t.Errorf("%d contents still wait in Redis, want %d", len(left), tc.wantLeft)
			}
		})
	}
}

// TestRunDeletesEndedContent starts the worker as a process does and waits
// for its first pass of maintenance, which runs at once and then every
// hour. It has to delete ended content with the worker's own time, and also
// where the setting is off by now: what was stored while it was on must
// still end.
func TestRunDeletesEndedContent(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)

	for _, mode := range []string{config.ContentFull, config.ContentRedacted, config.ContentNone, ""} {
		t.Run("with store.content "+mode, func(t *testing.T) {
			t.Parallel()

			stored := newDatabase()
			settings := &config.Config{
				Store:  config.Store{Content: mode, KeepContent: 72 * time.Hour, KeepEvents: time.Hour, KeepRefusals: 30 * 24 * time.Hour},
				Worker: config.Worker{ReapInterval: time.Hour, ProofInterval: time.Hour},
			}
			jobs := worker.New("worker", &statemocks.Jobs{}, settings, otelzap.New(zap.NewNop()),
				worker.WithDatabase(stored), worker.WithContents(&statemocks.Contents{}), worker.WithClock(func() time.Time { return now }))

			ctx, stop := context.WithCancel(t.Context())
			done := make(chan struct{})

			go func() {
				defer close(done)

				jobs.Run(ctx)
			}()

			deadline := time.After(10 * time.Second)

			for {
				if calls, at := stored.Expired(); calls > 0 {
					if !at.Equal(now) {
						t.Errorf("content that ended before %s was deleted, want before %s", at, now)
					}

					break
				}

				select {
				case <-deadline:
					t.Fatal("the worker never deleted ended content")
				case <-time.After(10 * time.Millisecond):
				}
			}

			stop()
			<-done

			// The same pass deletes old refusals, by their own age.
			if _, before := stored.Denials(); !before.Equal(now.Add(-30 * 24 * time.Hour)) {
				t.Errorf("refusals from before %s were deleted, want 30 days before now", before)
			}
		})
	}
}
