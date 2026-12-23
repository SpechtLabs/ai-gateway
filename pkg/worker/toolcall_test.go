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

// TestStoreCalls checks that the records of tool calls move from Redis
// to Postgres, and stay in Redis while Postgres is away.
func TestStoreCalls(t *testing.T) {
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

			calls := &statemocks.Calls{}

			for index := range tc.kept {
				if keepErr := calls.KeepCall(t.Context(), state.ToolCall{ID: strconv.Itoa(index), User: "entra:eva"}); keepErr != nil {
					t.Fatal(keepErr)
				}
			}

			if tc.unreadable {
				_ = calls.KeepCall(t.Context(), state.ToolCall{})
			}

			stored := newDatabase()
			stored.Worker.Problem = tc.problem

			jobs := worker.New("worker", &statemocks.Jobs{}, &config.Config{}, otelzap.New(zap.NewNop()), worker.WithDatabase(stored), worker.WithCalls(calls))

			if storeErr := jobs.StoreCalls(t.Context()); (storeErr != nil) != tc.wantErr {
				t.Fatalf("StoreCalls() = %v, want an error: %v", storeErr, tc.wantErr)
			}

			if saved, _ := stored.Calls(); len(saved) != tc.wantStored {
				t.Errorf("%d records of tool calls were stored, want %d", len(saved), tc.wantStored)
			}

			if left, _ := calls.WaitingCalls(t.Context(), 10_000); len(left) != tc.wantLeft {
				t.Errorf("%d records of tool calls still wait in Redis, want %d", len(left), tc.wantLeft)
			}
		})
	}
}
