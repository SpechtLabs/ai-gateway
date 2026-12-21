package worker_test

import (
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
