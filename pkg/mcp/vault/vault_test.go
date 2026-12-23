package vault_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/vault"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

func key(id string, fill byte) keyring.Key {
	return keyring.Key{ID: id, Secret: bytes.Repeat([]byte{fill}, keyring.KeySize)}
}

func entry() state.Vaulted {
	return state.Vaulted{Kind: state.KindGrant, User: "mock:eva", Server: "github", Issuer: "https://issuer.example"}
}

func TestSealAndOpen(t *testing.T) {
	sealer := vault.New(keyring.New("k1", []keyring.Key{key("k1", 1)}))
	secret := vault.Tokens{Access: "MARKER-access", Refresh: "MARKER-refresh"}

	sealed, sealErr := sealer.Seal(entry(), secret)
	if sealErr != nil {
		t.Fatalf("Seal() = %v", sealErr)
	}

	if strings.Contains(sealed.Sealed, "MARKER") || !strings.HasPrefix(sealed.Sealed, "aigw.mcp.v1.k1.") {
		t.Fatalf("Seal() = %q, want sealed text under the key k1", sealed.Sealed)
	}

	var opened vault.Tokens
	if openErr := sealer.Open(sealed, &opened); openErr != nil || opened != secret {
		t.Fatalf("Open() = %+v, %v, want what was sealed", opened, openErr)
	}

	again, _ := sealer.Seal(entry(), secret)
	if again.Sealed == sealed.Sealed {
		t.Error("the same secret sealed twice gives the same text")
	}
}

// TestOpenRefusesAnotherPlace is why a token can't be copied onto another
// person's record, another server's, or under another issuer.
func TestOpenRefusesAnotherPlace(t *testing.T) {
	sealer := vault.New(keyring.New("k1", []keyring.Key{key("k1", 1)}))
	sealed, _ := sealer.Seal(entry(), vault.Tokens{Access: "a"})

	cases := []struct {
		name   string
		change func(*state.Vaulted)
	}{
		{name: "another person", change: func(moved *state.Vaulted) { moved.User = "mock:ben" }},
		{name: "another server", change: func(moved *state.Vaulted) { moved.Server = "linear" }},
		{name: "another issuer", change: func(moved *state.Vaulted) { moved.Issuer = "https://evil.example" }},
		{name: "another kind", change: func(moved *state.Vaulted) { moved.Kind = state.KindClient }},
		{name: "a changed text", change: func(moved *state.Vaulted) { moved.Sealed = moved.Sealed[:len(moved.Sealed)-2] + "AA" }},
		{name: "no text", change: func(moved *state.Vaulted) { moved.Sealed = "" }},
		{name: "a text of something else", change: func(moved *state.Vaulted) { moved.Sealed = "aigw.content.v1.k1.AAAA" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			moved := sealed
			tc.change(&moved)

			var opened vault.Tokens
			if openErr := sealer.Open(moved, &opened); openErr == nil || opened.Access != "" {
				t.Fatalf("Open() = %+v, %v, want a refusal", opened, openErr)
			}
		})
	}
}

func TestRotation(t *testing.T) {
	old := vault.New(keyring.New("k1", []keyring.Key{key("k1", 1)}))
	both := vault.New(keyring.New("k2", []keyring.Key{key("k1", 1), key("k2", 2)}))
	onlyNew := vault.New(keyring.New("k2", []keyring.Key{key("k2", 2)}))

	sealed, _ := old.Seal(entry(), vault.Tokens{Access: "a"})

	var opened vault.Tokens
	if openErr := both.Open(sealed, &opened); openErr != nil || opened.Access != "a" {
		t.Fatalf("Open() with the old key kept = %+v, %v", opened, openErr)
	}

	if !both.Stale(sealed) || old.Stale(sealed) {
		t.Error("Stale() doesn't tell the old key from the active one")
	}

	openErr := onlyNew.Open(sealed, &opened)
	if openErr == nil || !strings.Contains(openErr.Error(), `"k1"`) {
		t.Fatalf("Open() without the old key = %v, want an error that names it", openErr)
	}

	if _, sealErr := vault.New(keyring.New("", nil)).Seal(entry(), vault.Tokens{}); sealErr == nil {
		t.Error("Seal() without a key worked")
	}
}
