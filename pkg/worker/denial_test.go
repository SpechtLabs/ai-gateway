package worker_test

import (
	"strconv"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/worker"
)

// TestStoreDenials copies why requests were refused from Redis to the
// database.
func TestStoreDenials(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		kept       int
		unreadable bool
		problem    humane.Error
		wantErr    bool
		wantStored int
		wantLeft   int
	}{
		{name: "nothing waits"},
		{name: "stores what waits, in more than one step", kept: 1200, wantStored: 1200},
		{name: "drops an entry nobody can read", kept: 1, unreadable: true, wantStored: 1},
		{name: "leaves it in Redis while Postgres is away", kept: 3, problem: humane.New("Postgres is away.", "Start it."), wantErr: true, wantLeft: 3},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			denials := &statemocks.Denials{}

			for index := range tc.kept {
				if keepErr := denials.KeepDenial(t.Context(), state.Denial{RequestID: strconv.Itoa(index), User: "entra:eva"}); keepErr != nil {
					t.Fatal(keepErr)
				}
			}

			if tc.unreadable {
				_ = denials.KeepDenial(t.Context(), state.Denial{})
			}

			stored := newDatabase()
			stored.Worker.Problem = tc.problem

			jobs := worker.New("worker", &statemocks.Jobs{}, &config.Config{}, otelzap.New(zap.NewNop()), worker.WithDatabase(stored), worker.WithDenials(denials))

			if storeErr := jobs.StoreDenials(t.Context()); (storeErr != nil) != tc.wantErr {
				t.Fatalf("StoreDenials() = %v, want an error: %v", storeErr, tc.wantErr)
			}

			if saved, _ := stored.Denials(); len(saved) != tc.wantStored {
				t.Errorf("%d refusals were stored, want %d", len(saved), tc.wantStored)
			}

			if left, _ := denials.WaitingDenials(t.Context(), 10_000); len(left) != tc.wantLeft {
				t.Errorf("%d refusals still wait in Redis, want %d", len(left), tc.wantLeft)
			}
		})
	}
}
