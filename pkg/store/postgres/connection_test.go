package postgres_test

import (
	"context"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

func TestConnection(t *testing.T) {
	t.Parallel()

	settings, password := postgrestest.Empty(t)

	var dialed atomic.Int64

	dialer := func(ctx context.Context, network, address string) (net.Conn, error) {
		dialed.Add(1)

		return (&net.Dialer{}).DialContext(ctx, network, address)
	}

	database, openErr := postgres.Open(t.Context(), settings, password, postgres.WithDialer(dialer))
	if openErr != nil {
		t.Fatal(openErr.Display())
	}
	defer database.Close()

	if migrateErr := database.Migrate(t.Context()); migrateErr != nil || dialed.Load() == 0 {
		t.Errorf("dialed %d times, %v", dialed.Load(), migrateErr)
	}
}

// A server without TLS must never get a password from a login that needs it.
func TestTLSIsRequired(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"require", "verify-full"} {
		settings, password := postgrestest.Empty(t)
		settings.TLS = mode

		database, openErr := postgres.Open(t.Context(), settings, password)
		if openErr != nil {
			t.Fatal(openErr.Display())
		}

		if migrateErr := database.Migrate(t.Context()); migrateErr == nil || !strings.Contains(migrateErr.Display(), "TLS") {
			t.Errorf("%s without TLS = %v", mode, migrateErr)
		}

		database.Close()
	}

	if _, openErr := postgres.Open(t.Context(), postgres.Settings{Address: "db:5432", TLS: "nonsense"}); openErr == nil {
		t.Error("an unknown TLS mode was accepted")
	}
}

func TestPasswordIsAskedPerConnection(t *testing.T) {
	t.Parallel()

	settings, _ := postgrestest.Empty(t)

	var asked atomic.Int64

	database, openErr := postgres.Open(t.Context(), settings, postgres.WithPassword(func(context.Context) (string, humane.Error) {
		asked.Add(1)

		return "", humane.New("The login has expired.", "Log in again.")
	}))
	if openErr != nil {
		t.Fatal(openErr.Display())
	}
	defer database.Close()

	for range 2 {
		if currentErr := database.Current(t.Context()); currentErr == nil || !strings.Contains(currentErr.Display(), "The login has expired.") {
			t.Errorf("error = %v", currentErr)
		}
	}

	if asked.Load() < 2 {
		t.Errorf("the password was asked %d times", asked.Load())
	}
}
