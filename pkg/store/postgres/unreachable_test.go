package postgres_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
)

// "Check that Postgres is up" sends people the wrong way when the password
// is missing or the server has no TLS.
func TestUnreachableNamesTheCause(t *testing.T) {
	t.Parallel()

	missing := humane.New(`The environment variable "AIGW_POSTGRES_PASSWORD" is empty.`, "Set it and restart the gateway.")

	cases := []struct {
		name  string
		cause error
		says  []string
		not   string
	}{
		{name: "a password that could not be read", cause: fmt.Errorf("connect: %w", missing),
			says: []string{"The password for Postgres could not be read.", "store.postgres.password", "AIGW_POSTGRES_PASSWORD"}, not: "Postgres is up"},
		{name: "a server without TLS", cause: errors.New("failed to connect to `user=aigw database=aigw`: 127.0.0.1:5432 (127.0.0.1): tls error: server refused TLS connection"),
			says: []string{"answers without TLS", "store.postgres.tls: disable"}, not: "Postgres is up"},
		{name: "nobody listens", cause: errors.New("dial tcp 127.0.0.1:5432: connect: connection refused"),
			says: []string{"Postgres can't be reached.", "connection refused"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := postgres.Unreachable(tc.cause).Display()

			for _, want := range tc.says {
				if !strings.Contains(got, want) {
					t.Errorf("the error doesn't say %q:\n%s", want, got)
				}
			}

			if tc.not != "" && strings.Contains(got, tc.not) {
				t.Errorf("the error says %q:\n%s", tc.not, got)
			}
		})
	}
}
