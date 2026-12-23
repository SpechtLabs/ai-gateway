package redis_test

import (
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

func grantOf(user, server, sealed string) state.Vaulted {
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

	return state.Vaulted{
		Kind: state.KindGrant, User: user, Server: server, Issuer: "https://issuer.example", Scopes: []string{"repo"},
		State: state.GrantConnected, ConnectedAt: at, UpdatedAt: at, ExpiresAt: at.Add(time.Hour), Sealed: sealed,
	}
}

// TestVaultKeepsOneVersion is what makes two replicas that refresh at once
// safe: only the one that saw the current version writes.
func TestVaultKeepsOneVersion(t *testing.T) {
	store, _, _ := newStore(t)
	ctx := t.Context()

	cases := []struct {
		name     string
		sealed   string
		expected int64
		written  bool
	}{
		{name: "the first", sealed: "one", expected: 0, written: true},
		{name: "a second first", sealed: "other", expected: 0},
		{name: "a change of the current", sealed: "two", expected: 1, written: true},
		{name: "a change of what it was before", sealed: "late", expected: 1},
	}

	for _, tc := range cases {
		written, keepErr := store.Vault(ctx, grantOf("mock:eva", "github", tc.sealed), tc.expected)
		if keepErr != nil || written != tc.written {
			t.Fatalf("%s: Vault() = %v, %v, want %v", tc.name, written, keepErr, tc.written)
		}
	}

	kept, found, readErr := store.Vaulted(ctx, state.KindGrant, "mock:eva", "github")
	if readErr != nil || !found || kept.Sealed != "two" || kept.Version != 2 || kept.Scopes[0] != "repo" || !kept.ExpiresAt.Equal(grantOf("", "", "").ExpiresAt) {
		t.Fatalf("Vaulted() = %+v, %v, %v", kept, found, readErr)
	}

	if _, missing, _ := store.Vaulted(ctx, state.KindGrant, "mock:ben", "github"); missing {
		t.Error("another person has the grant")
	}
}

func TestVaultListsDropsAndTellsTheWorkers(t *testing.T) {
	store, _, _ := newStore(t)
	ctx := t.Context()

	for _, server := range []string{"github", "linear"} {
		if _, keepErr := store.Vault(ctx, grantOf("mock:eva", server, "s"), 0); keepErr != nil {
			t.Fatalf("Vault(%s) = %v", server, keepErr)
		}
	}

	// A registration of the gateway is no grant of a person.
	if _, keepErr := store.Vault(ctx, state.Vaulted{Kind: state.KindClient, Server: "github", Sealed: "c"}, 0); keepErr != nil {
		t.Fatalf("Vault(client) = %v", keepErr)
	}

	if dropErr := store.Drop(ctx, state.KindGrant, "mock:eva", "linear", time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)); dropErr != nil {
		t.Fatalf("Drop() = %v", dropErr)
	}

	grants, listErr := store.VaultedOf(ctx, "mock:eva")
	if listErr != nil || len(grants) != 1 || grants[0].Server != "github" {
		t.Fatalf("VaultedOf() = %+v, %v, want only github", grants, listErr)
	}

	if own, _ := store.VaultedOf(ctx, ""); len(own) != 0 {
		t.Errorf("VaultedOf(\"\") = %+v, want no grants", own)
	}

	waiting, waitErr := store.WaitingVaulted(ctx, 10)
	if waitErr != nil || len(waiting) != 4 {
		t.Fatalf("WaitingVaulted() = %d entries, %v, want 4", len(waiting), waitErr)
	}

	last := waiting[3].Vaulted
	if !last.Deleted || last.Server != "linear" || last.Version != 2 {
		t.Errorf("the last change is %+v, want the removal of linear with version 2", last)
	}

	identifiers := make([]string, 0, len(waiting))
	for _, change := range waiting {
		identifiers = append(identifiers, change.ID)
	}

	if forgetErr := store.ForgetVaulted(ctx, identifiers); forgetErr != nil {
		t.Fatalf("ForgetVaulted() = %v", forgetErr)
	}

	if rest, _ := store.WaitingVaulted(ctx, 10); len(rest) != 0 {
		t.Errorf("%d changes are left", len(rest))
	}
}

func TestVaultRestoreKeepsWhatIsNewer(t *testing.T) {
	store, _, _ := newStore(t)
	ctx := t.Context()

	if _, keepErr := store.Vault(ctx, grantOf("mock:eva", "github", "one"), 0); keepErr != nil {
		t.Fatalf("Vault() = %v", keepErr)
	}

	if _, keepErr := store.Vault(ctx, grantOf("mock:eva", "github", "two"), 1); keepErr != nil {
		t.Fatalf("Vault() = %v", keepErr)
	}

	older, lost := grantOf("mock:eva", "github", "from the database"), grantOf("mock:eva", "linear", "lost")
	older.Version, lost.Version = 1, 7

	if restoreErr := store.RestoreVaulted(ctx, []state.Vaulted{older, lost}); restoreErr != nil {
		t.Fatalf("RestoreVaulted() = %v", restoreErr)
	}

	if kept, _, _ := store.Vaulted(ctx, state.KindGrant, "mock:eva", "github"); kept.Sealed != "two" {
		t.Errorf("the newer entry was replaced by %q", kept.Sealed)
	}

	if kept, found, _ := store.Vaulted(ctx, state.KindGrant, "mock:eva", "linear"); !found || kept.Sealed != "lost" || kept.Version != 7 {
		t.Errorf("the lost entry is %+v, %v", kept, found)
	}

	// What was removed stays removed, even if the database still has it.
	_ = store.Drop(ctx, state.KindGrant, "mock:eva", "linear", time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC))

	stale := grantOf("mock:eva", "linear", "from the database")
	stale.Version = 7

	_ = store.RestoreVaulted(ctx, []state.Vaulted{stale})

	if _, found, _ := store.Vaulted(ctx, state.KindGrant, "mock:eva", "linear"); found {
		t.Error("a restore brought back an entry that was removed")
	}

	// Connecting again works on top of the removal.
	removed, _, _ := store.Vaulted(ctx, state.KindGrant, "mock:eva", "linear")
	if written, _ := store.Vault(ctx, grantOf("mock:eva", "linear", "again"), removed.Version); !written {
		t.Error("a new entry can't be written after a removal")
	}

	// A restore is no change, so the workers hear nothing of it.
	if waiting, _ := store.WaitingVaulted(ctx, 10); len(waiting) != 4 {
		t.Errorf("%d changes wait, want 4: three writes and a removal", len(waiting))
	}
}

func TestVaultHold(t *testing.T) {
	store, _, _ := newStore(t)
	ctx := t.Context()

	steps := []struct {
		name  string
		owner string
		held  bool
	}{
		{name: "the first takes it", owner: "a", held: true},
		{name: "the same renews it", owner: "a", held: true},
		{name: "another doesn't get it", owner: "b"},
	}

	for _, step := range steps {
		held, holdErr := store.Hold(ctx, "mock:eva", "github", step.owner, time.Minute)
		if holdErr != nil || held != step.held {
			t.Fatalf("%s: Hold() = %v, %v", step.name, held, holdErr)
		}
	}

	// Only the owner can give it back.
	_ = store.Release(ctx, "mock:eva", "github", "b")

	if held, _ := store.Hold(ctx, "mock:eva", "github", "b", time.Minute); held {
		t.Fatal("somebody else released the lock")
	}

	_ = store.Release(ctx, "mock:eva", "github", "a")

	if held, _ := store.Hold(ctx, "mock:eva", "github", "b", time.Minute); !held {
		t.Fatal("the lock is still held after its owner released it")
	}

	if held, _ := store.Hold(ctx, "mock:eva", "linear", "c", time.Minute); !held {
		t.Error("the lock of one server holds another")
	}
}
