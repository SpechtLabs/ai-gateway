package mocks

import (
	"context"
	"strconv"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Vault holds the entries of the vault in memory, with the same rules as
// Redis: a write needs the version it expects, and a lock has one owner.
type Vault struct {
	// Problem fails every method, if set.
	Problem humane.Error

	mutex   sync.Mutex
	entries map[string]state.Vaulted
	locks   map[string]string
	next    int
	waiting []state.WaitingVaulted
}

var (
	_ state.Vault     = (*Vault)(nil)
	_ state.VaultJobs = (*Vault)(nil)
)

func vaultKey(kind, user, server string) string { return kind + "\x00" + user + "\x00" + server }

// Vaulted implements state.Vault.
func (vault *Vault) Vaulted(_ context.Context, kind, user, server string) (state.Vaulted, bool, humane.Error) {
	vault.mutex.Lock()
	defer vault.mutex.Unlock()

	entry, found := vault.entries[vaultKey(kind, user, server)]
	if entry.Deleted {
		return state.Vaulted{Version: entry.Version}, false, vault.Problem
	}

	return entry, found, vault.Problem
}

// VaultedOf implements state.Vault.
func (vault *Vault) VaultedOf(_ context.Context, user string) ([]state.Vaulted, humane.Error) {
	vault.mutex.Lock()
	defer vault.mutex.Unlock()

	found := []state.Vaulted{}

	for _, entry := range vault.entries {
		if entry.User == user && entry.Kind == state.KindGrant && !entry.Deleted {
			found = append(found, entry)
		}
	}

	return found, vault.Problem
}

// Vault implements state.Vault.
func (vault *Vault) Vault(_ context.Context, entry state.Vaulted, expected int64) (bool, humane.Error) {
	vault.mutex.Lock()
	defer vault.mutex.Unlock()

	if vault.Problem != nil {
		return false, vault.Problem
	}

	key := vaultKey(entry.Kind, entry.User, entry.Server)
	if vault.entries[key].Version != expected {
		return false, nil
	}

	if vault.entries == nil {
		vault.entries = map[string]state.Vaulted{}
	}

	entry.Version, entry.Deleted = expected+1, false
	vault.entries[key] = entry
	vault.add(entry)

	return true, nil
}

func (vault *Vault) add(entry state.Vaulted) {
	vault.next++
	vault.waiting = append(vault.waiting, state.WaitingVaulted{ID: strconv.Itoa(vault.next), Vaulted: entry})
}

// Drop implements state.Vault.
func (vault *Vault) Drop(_ context.Context, kind, user, server string, now time.Time) humane.Error {
	vault.mutex.Lock()
	defer vault.mutex.Unlock()

	if vault.Problem != nil {
		return vault.Problem
	}

	key := vaultKey(kind, user, server)
	if vault.entries == nil {
		vault.entries = map[string]state.Vaulted{}
	}

	removed := state.Vaulted{Kind: kind, User: user, Server: server, UpdatedAt: now, Version: vault.entries[key].Version + 1, Deleted: true}
	vault.entries[key] = removed
	vault.add(removed)

	return nil
}

// Hold implements state.Vault. A lease never ends here.
func (vault *Vault) Hold(_ context.Context, user, server, owner string, _ time.Duration) (bool, humane.Error) {
	vault.mutex.Lock()
	defer vault.mutex.Unlock()

	if vault.locks == nil {
		vault.locks = map[string]string{}
	}

	key := user + "\x00" + server
	if holder, taken := vault.locks[key]; taken && holder != owner {
		return false, vault.Problem
	}

	vault.locks[key] = owner

	return true, vault.Problem
}

// Release implements state.Vault.
func (vault *Vault) Release(_ context.Context, user, server, owner string) humane.Error {
	vault.mutex.Lock()
	defer vault.mutex.Unlock()

	if key := user + "\x00" + server; vault.locks[key] == owner {
		delete(vault.locks, key)
	}

	return vault.Problem
}

// WaitingVaulted implements state.VaultJobs.
func (vault *Vault) WaitingVaulted(_ context.Context, count int64) ([]state.WaitingVaulted, humane.Error) {
	vault.mutex.Lock()
	defer vault.mutex.Unlock()

	return append([]state.WaitingVaulted{}, vault.waiting[:min(int(count), len(vault.waiting))]...), vault.Problem
}

// ForgetVaulted implements state.VaultJobs.
func (vault *Vault) ForgetVaulted(_ context.Context, identifiers []string) humane.Error {
	vault.mutex.Lock()
	defer vault.mutex.Unlock()

	kept := vault.waiting[:0]

	for _, change := range vault.waiting {
		forgotten := false

		for _, identifier := range identifiers {
			forgotten = forgotten || identifier == change.ID
		}

		if !forgotten {
			kept = append(kept, change)
		}
	}

	vault.waiting = kept

	return vault.Problem
}

// RestoreVaulted implements state.VaultJobs.
func (vault *Vault) RestoreVaulted(_ context.Context, entries []state.Vaulted) humane.Error {
	vault.mutex.Lock()
	defer vault.mutex.Unlock()

	if vault.entries == nil {
		vault.entries = map[string]state.Vaulted{}
	}

	for _, entry := range entries {
		key := vaultKey(entry.Kind, entry.User, entry.Server)
		if vault.entries[key].Version < entry.Version {
			vault.entries[key] = entry
		}
	}

	return vault.Problem
}
