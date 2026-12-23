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

func signIn(user, sealed string) state.Vaulted {
	return state.Vaulted{Kind: state.KindGrant, User: user, Server: "github", State: state.GrantConnected, Sealed: sealed}
}

// TestStoreVault copies changed sign-ins to the database, and leaves them
// in Redis while the database is away.
func TestStoreVault(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		problem  humane.Error
		wantErr  bool
		stored   int
		wantLeft int
	}{
		{name: "stores what changed", stored: 2},
		{name: "leaves it in Redis while Postgres is away", problem: humane.New("Postgres is away.", "Start it."), wantErr: true, wantLeft: 3},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			vault := &statemocks.Vault{}
			_, _ = vault.Vault(t.Context(), signIn("entra:eva", "one"), 0)
			_, _ = vault.Vault(t.Context(), signIn("entra:eva", "two"), 1)
			_, _ = vault.Vault(t.Context(), signIn("entra:ben", "bens"), 0)

			stored := newDatabase()
			stored.Worker.Problem = tc.problem

			jobs := worker.New("worker", &statemocks.Jobs{}, &config.Config{}, otelzap.New(zap.NewNop()), worker.WithDatabase(stored), worker.WithVault(vault))

			if storeErr := jobs.StoreVault(t.Context()); (storeErr != nil) != tc.wantErr {
				t.Fatalf("StoreVault() = %v, want an error: %v", storeErr, tc.wantErr)
			}

			stored.Worker.Problem = nil

			if entries, _ := stored.Vault(t.Context()); len(entries) != tc.stored {
				t.Errorf("the database has %d entries, want %d", len(entries), tc.stored)
			}

			if left, _ := vault.WaitingVaulted(t.Context(), 100); len(left) != tc.wantLeft {
				t.Errorf("%d changes are left in Redis, want %d", len(left), tc.wantLeft)
			}
		})
	}
}

// TestAnEmptyRedisGetsTheSignInsBack is what keeps people connected when
// Redis loses its data: nobody has to give their consent again, and a
// sign-in that was removed stays removed.
func TestAnEmptyRedisGetsTheSignInsBack(t *testing.T) {
	t.Parallel()

	before := &statemocks.Vault{}
	_, _ = before.Vault(t.Context(), signIn("entra:eva", "evas"), 0)
	_, _ = before.Vault(t.Context(), signIn("entra:ben", "bens"), 0)
	_ = before.Drop(t.Context(), state.KindGrant, "entra:ben", "github", time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC))

	stored := newDatabase()
	logger := otelzap.New(zap.NewNop())

	if storeErr := worker.New("worker", &statemocks.Jobs{}, &config.Config{}, logger, worker.WithDatabase(stored), worker.WithVault(before)).StoreVault(t.Context()); storeErr != nil {
		t.Fatalf("StoreVault() = %v", storeErr)
	}

	// Redis is new and knows nothing. Eva connects again right away, which
	// is newer than what the database has.
	after := &statemocks.Vault{}
	jobs := &statemocks.Jobs{Empty: true}

	if reapErr := worker.New("worker", jobs, &config.Config{}, logger, worker.WithDatabase(stored), worker.WithVault(after)).Reap(t.Context()); reapErr != nil {
		t.Fatalf("Reap() = %v", reapErr)
	}

	eva, found, _ := after.Vaulted(t.Context(), state.KindGrant, "entra:eva", "github")
	if !found || eva.Sealed != "evas" || eva.Version != 1 {
		t.Fatalf("Eva's sign-in came back as %+v, %v", eva, found)
	}

	if _, found, _ = after.Vaulted(t.Context(), state.KindGrant, "entra:ben", "github"); found {
		t.Fatal("a sign-in that was removed came back")
	}

	if waiting, _ := after.WaitingVaulted(t.Context(), 10); len(waiting) != 0 {
		t.Errorf("the restore left %d changes for the database, which already has them", len(waiting))
	}
}
