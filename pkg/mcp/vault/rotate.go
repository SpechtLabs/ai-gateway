package vault

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// Rotation is what one pass over the vault found and did.
type Rotation struct {
	// Sealed is how many entries the pass sealed with the active key.
	Sealed int

	// Keys counts the entries by the key that seals them after the pass.
	// A key that is missing here seals nothing any more, and can be taken
	// out of `mcp.vault.keys`.
	Keys map[string]int

	// Unreadable is how many entries are sealed with a key this gateway
	// doesn't have, or were damaged.
	Unreadable int
}

// Rotator seals what an older key still seals with the active one, so that
// a key can be taken out of the configuration some time after another one
// became active. It runs where the database is, which has the list of all
// entries, and writes through Redis like every other change.
type Rotator struct {
	sealer  *Sealer
	entries state.Vault
	stored  store.Vaults
}

// NewRotator returns a rotator.
func NewRotator(sealer *Sealer, entries state.Vault, stored store.Vaults) *Rotator {
	return &Rotator{sealer: sealer, entries: entries, stored: stored}
}

// Rotate makes one pass. An entry somebody changes at the same moment is
// left alone: their write already used the active key.
func (rotator *Rotator) Rotate(ctx context.Context) (Rotation, humane.Error) {
	done := Rotation{Keys: map[string]int{}}

	stored, readErr := rotator.stored.Vault(ctx)
	if readErr != nil {
		return done, humane.Wrap(readErr, "The stored sign-ins at MCP servers can't be listed.", "Check the connection to Postgres.")
	}

	for _, listed := range stored {
		if listed.Deleted || listed.Sealed == "" {
			continue
		}

		// The database may be a second behind. Redis has what counts.
		current, found, currentErr := rotator.entries.Vaulted(ctx, listed.Kind, listed.User, listed.Server)
		if currentErr != nil {
			return done, currentErr
		}

		if !found || current.Sealed == "" {
			continue
		}

		kept, turnErr := rotator.turn(ctx, current, &done)
		if turnErr != nil {
			return done, turnErr
		}

		done.Keys[KeyOf(kept)]++
	}

	return done, nil
}

// turn seals one entry again if it needs it, and returns what is stored
// afterwards.
func (rotator *Rotator) turn(ctx context.Context, current state.Vaulted, done *Rotation) (state.Vaulted, humane.Error) {
	sealed, changed, sealErr := rotator.sealer.Reseal(current)
	if sealErr != nil {
		// One entry nobody can open doesn't stop the others.
		done.Unreadable++

		return current, nil
	}

	if !changed {
		return current, nil
	}

	written, writeErr := rotator.entries.Vault(ctx, sealed, current.Version)
	if writeErr != nil {
		return current, writeErr
	}

	if !written {
		return sealed, nil
	}

	done.Sealed++

	return sealed, nil
}
