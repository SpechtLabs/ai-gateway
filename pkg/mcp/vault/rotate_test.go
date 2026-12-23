package vault_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/vault"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
	storemocks "github.com/spechtlabs/ai-gateway/pkg/store/mocks"
)

// TestRotatorSealsWithTheActiveKey: after the active key changed, one pass
// leaves nothing under the old key that this gateway can open, and says
// which keys are still in use.
func TestRotatorSealsWithTheActiveKey(t *testing.T) {
	old := vault.New(keyring.New("k1", []keyring.Key{key("k1", 1)}))
	foreign := vault.New(keyring.New("k0", []keyring.Key{key("k0", 9)}))
	current := vault.New(keyring.New("k2", []keyring.Key{key("k1", 1), key("k2", 2)}))

	entries, stored := &statemocks.Vault{}, &storemocks.Worker{}

	put := func(sealer *vault.Sealer, user string, secret vault.Tokens) {
		t.Helper()

		grant := entry()
		grant.User = user

		sealed, sealErr := sealer.Seal(grant, secret)
		if sealErr != nil {
			t.Fatalf("Seal() = %v", sealErr)
		}

		if _, writeErr := entries.Vault(t.Context(), sealed, 0); writeErr != nil {
			t.Fatalf("Vault() = %v", writeErr)
		}
	}

	put(old, "mock:eva", vault.Tokens{Access: "eva-access", Refresh: "eva-refresh"})
	put(current, "mock:bob", vault.Tokens{Access: "bob-access"})
	put(foreign, "mock:kim", vault.Tokens{Access: "kim-access"})
	put(old, "mock:gone", vault.Tokens{Access: "gone"})

	// The database has what the worker copied, a removed entry included.
	if dropErr := entries.Drop(t.Context(), state.KindGrant, "mock:gone", "github", entry().ConnectedAt); dropErr != nil {
		t.Fatalf("Drop() = %v", dropErr)
	}

	waiting, _ := entries.WaitingVaulted(t.Context(), 100)
	for _, change := range waiting {
		_ = stored.SaveVault(t.Context(), []state.Vaulted{change.Vaulted})
	}

	rotator := vault.NewRotator(current, entries, stored)

	done, rotateErr := rotator.Rotate(t.Context())
	if rotateErr != nil {
		t.Fatalf("Rotate() = %v", rotateErr)
	}

	if done.Sealed != 1 || done.Unreadable != 1 || done.Keys["k2"] != 2 || done.Keys["k0"] != 1 || done.Keys["k1"] != 0 {
		t.Fatalf("Rotate() = %+v, want one sealed again, one unreadable, and nothing left under k1", done)
	}

	kept, _, _ := entries.Vaulted(t.Context(), state.KindGrant, "mock:eva", "github")

	var opened vault.Tokens
	if openErr := current.Open(kept, &opened); openErr != nil || opened.Refresh != "eva-refresh" || vault.KeyOf(kept) != "k2" || kept.Version != 2 {
		t.Fatalf("after the pass: %+v, %v, key %q, version %d", opened, openErr, vault.KeyOf(kept), kept.Version)
	}

	// A second pass has nothing to do.
	if again, _ := rotator.Rotate(t.Context()); again.Sealed != 0 {
		t.Fatalf("a second Rotate() sealed %d entries", again.Sealed)
	}
}
