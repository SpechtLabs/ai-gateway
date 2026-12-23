package worker

import (
	"context"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// vaultInterval is how often changed sign-ins are copied. What Redis
	// loses before a copy costs a person one new consent, so it is short.
	vaultInterval = time.Second

	// vaultBatch is how many changes one step copies.
	vaultBatch = 500
)

// StoreVault copies changed sign-ins at MCP servers from Redis to
// Postgres. Two workers may copy the same ones, which changes nothing. The
// worker never opens what it copies: it has no key for it.
func (worker *Worker) StoreVault(ctx context.Context) humane.Error {
	for ctx.Err() == nil {
		waiting, readErr := worker.vault.WaitingVaulted(ctx, vaultBatch)
		if readErr != nil || len(waiting) == 0 {
			return readErr
		}

		identifiers, entries := make([]string, 0, len(waiting)), make([]state.Vaulted, 0, len(waiting))

		for _, change := range waiting {
			identifiers = append(identifiers, change.ID)

			// A change nobody could read has no kind.
			if change.Vaulted.Kind != "" {
				entries = append(entries, change.Vaulted)
			}
		}

		if saveErr := worker.database.SaveVault(ctx, entries); saveErr != nil {
			return humane.Wrap(saveErr, "The sign-ins at MCP servers can't be stored.", "They wait in Redis until they are. Check the connection to Postgres.")
		}

		if forgetErr := worker.vault.ForgetVaulted(ctx, identifiers); forgetErr != nil {
			return forgetErr
		}
	}

	return nil
}

// restoreVault gives a Redis that lost its data the sign-ins back. What
// Redis still has in the same or a newer version stays as it is.
func (worker *Worker) restoreVault(ctx context.Context) humane.Error {
	if worker.vault == nil || worker.database == nil {
		return nil
	}

	// What Redis still holds for the database goes there first. Otherwise
	// the database would answer with a version Redis has moved past.
	if storeErr := worker.StoreVault(ctx); storeErr != nil {
		return storeErr
	}

	entries, readErr := worker.database.Vault(ctx)
	if readErr != nil {
		return humane.Wrap(readErr, "The sign-ins at MCP servers can't be put back into Redis.", "Check the connection to Postgres.")
	}

	return worker.vault.RestoreVaulted(ctx, entries)
}
