package postgres

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// SaveDocument implements store.Documents.
func (database *Database) SaveDocument(ctx context.Context, document state.Document, now time.Time) humane.Error {
	_, saveErr := database.pool.Exec(ctx, `
		INSERT INTO documents (name, version, content, stored_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (name) DO UPDATE SET
			version = excluded.version, content = excluded.content, stored_at = excluded.stored_at`,
		document.Name, document.Version, slices.Concat([]byte{}, document.Content), now)
	if saveErr != nil {
		return humane.Wrap(saveErr, "A document could not be stored.", advice)
	}

	return nil
}

// Document implements store.Documents.
func (database *Database) Document(ctx context.Context, name string) (state.Document, humane.Error) {
	document := state.Document{Name: name}

	readErr := database.pool.QueryRow(ctx, `SELECT version, content FROM documents WHERE name = $1`, name).Scan(&document.Version, &document.Content)
	if readErr != nil && !errors.Is(readErr, pgx.ErrNoRows) {
		return state.Document{}, humane.Wrap(readErr, "A stored document could not be read.", advice)
	}

	return document, nil
}

// SavePrices implements store.Worker.
func (database *Database) SavePrices(ctx context.Context, prices []store.Price, now time.Time) humane.Error {
	sorted := slices.SortedFunc(slices.Values(prices), func(left, right store.Price) int {
		return cmp.Or(cmp.Compare(left.Upstream, right.Upstream), cmp.Compare(left.Model, right.Model))
	})

	batch := &pgx.Batch{}

	for _, price := range sorted {
		encoded, encodeErr := json.Marshal(price.Price)
		if encodeErr != nil {
			return humane.Wrap(encodeErr, "A price could not be encoded.", "This is a bug. Please report it.")
		}

		batch.Queue(`
			UPDATE prices SET valid_to = $3
			WHERE upstream = $1 AND model = $2 AND valid_to IS NULL AND price <> $4::jsonb`,
			price.Upstream, price.Model, now, string(encoded))
		batch.Queue(`
			INSERT INTO prices (upstream, model, valid_from, price) VALUES ($1, $2, $3, $4)
			ON CONFLICT DO NOTHING`,
			price.Upstream, price.Model, now, string(encoded))
	}

	saveErr := database.transact(ctx, func(transaction pgx.Tx) error {
		return transaction.SendBatch(ctx, batch).Close()
	})
	if saveErr != nil {
		return humane.Wrap(saveErr, "The prices could not be stored.", advice)
	}

	return nil
}
