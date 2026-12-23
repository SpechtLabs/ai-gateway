package postgres_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// TestVault stores the sign-ins at MCP servers and reads them back for a
// restore. A version only ever goes up.
func TestVault(t *testing.T) {
	database := postgrestest.New(t)
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

	grant := func(version int64, sealed string) state.Vaulted {
		return state.Vaulted{
			Kind: state.KindGrant, User: "entra:eva", Server: "github", Issuer: "https://issuer.example", Scopes: []string{"repo", "read:org"},
			State: state.GrantConnected, ConnectedAt: at, UpdatedAt: at.Add(time.Duration(version) * time.Minute), ExpiresAt: at.Add(time.Hour),
			Version: version, Sealed: sealed,
		}
	}

	client := state.Vaulted{Kind: state.KindClient, Server: "github", Issuer: "https://issuer.example", ConnectedAt: at, UpdatedAt: at, Version: 1, Sealed: "client"}
	removed := state.Vaulted{Kind: state.KindGrant, User: "entra:ben", Server: "github", UpdatedAt: at, Version: 4, Deleted: true}

	steps := [][]state.Vaulted{
		{grant(1, "one"), client},
		// The newer one arrives before the older one, and twice.
		{grant(3, "three"), grant(2, "two"), grant(3, "three")},
		{{Kind: state.KindGrant, User: "entra:ben", Server: "github", ConnectedAt: at, UpdatedAt: at, Version: 3, Sealed: "bens"}, removed},
		nil,
	}

	for _, entries := range steps {
		if saveErr := database.SaveVault(t.Context(), entries); saveErr != nil {
			t.Fatalf("SaveVault() = %v", saveErr)
		}
	}

	stored, readErr := database.Vault(t.Context())
	if readErr != nil {
		t.Fatalf("Vault() = %v", readErr)
	}

	want := []state.Vaulted{client, removed, grant(3, "three")}
	if !reflect.DeepEqual(stored, want) {
		t.Fatalf("Vault() =\n%+v\nwant\n%+v", stored, want)
	}
}
