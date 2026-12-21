package redis

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Renew implements state.Replica.
func (store *Store) Renew(ctx context.Context, replica string, lease time.Duration) humane.Error {
	ctx, cancel := bounded(ctx)
	defer cancel()

	if setErr := store.client.Set(ctx, keyLease(replica), 1, lease).Err(); setErr != nil {
		return humane.Wrap(setErr, "The replica's lease could not be renewed.", advice)
	}

	return nil
}

// PublishProof implements state.Jobs.
func (store *Store) PublishProof(ctx context.Context, proof retention.Proof) humane.Error {
	encoded, encodeErr := json.Marshal(proof)
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "The retention proof could not be encoded.", adviceBug)
	}

	if setErr := store.client.HSet(ctx, keyProofs, proof.Upstream, encoded).Err(); setErr != nil {
		return humane.Wrap(setErr, "The retention proof could not be published.", advice)
	}

	return nil
}

// Publish implements state.Jobs. An empty version takes the document back.
func (store *Store) Publish(ctx context.Context, document state.Document) humane.Error {
	_, pipeErr := store.client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		if document.Version == "" {
			pipe.HDel(ctx, keyDocuments, document.Name)
			pipe.HDel(ctx, keyVersions, document.Name)

			return nil
		}

		pipe.HSet(ctx, keyDocuments, document.Name, document.Content)
		pipe.HSet(ctx, keyVersions, document.Name, document.Version)

		return nil
	})
	if pipeErr != nil {
		return humane.Wrap(pipeErr, "A document could not be published.", advice)
	}

	return nil
}

// Published implements state.Replica.
func (store *Store) Published(ctx context.Context, name string) (state.Document, humane.Error) {
	ctx, cancel := bounded(ctx)
	defer cancel()

	var content, version *redis.StringCmd

	_, pipeErr := store.client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		content, version = pipe.HGet(ctx, keyDocuments, name), pipe.HGet(ctx, keyVersions, name)

		return nil
	})
	if pipeErr != nil && !errors.Is(pipeErr, redis.Nil) {
		return state.Document{}, humane.Wrap(pipeErr, "A document could not be read.", advice)
	}

	return state.Document{Name: name, Version: version.Val(), Content: []byte(content.Val())}, nil
}

// Snapshot implements state.Replica.
func (store *Store) Snapshot(ctx context.Context) (state.Snapshot, humane.Error) {
	ctx, cancel := bounded(ctx)
	defer cancel()

	// In one step, so that the mark speaks for what is read with it.
	pipe := store.client.TxPipeline()
	ready := pipe.Exists(ctx, keyReady)
	proofs, blocked := pipe.HGetAll(ctx, keyProofs), pipe.HGetAll(ctx, keyBlocked)
	versions, totals := pipe.HGetAll(ctx, keyVersions), pipe.HGetAll(ctx, keyTotals)

	if _, pipeErr := pipe.Exec(ctx); pipeErr != nil {
		return state.Snapshot{}, humane.Wrap(pipeErr, "The shared settings could not be read.", advice)
	}

	snapshot := state.Snapshot{Incomplete: ready.Val() == 0, Blocked: blocked.Val(), Versions: versions.Val(), Totals: map[string]cost.Micros{}}

	for _, encoded := range proofs.Val() {
		var proof retention.Proof
		if decodeErr := json.Unmarshal([]byte(encoded), &proof); decodeErr != nil {
			return state.Snapshot{}, humane.Wrap(decodeErr, "A retention proof is damaged.", "Check that all replicas run compatible versions.")
		}

		snapshot.Proofs = append(snapshot.Proofs, proof)
	}

	slices.SortFunc(snapshot.Proofs, func(one, other retention.Proof) int {
		if one.Upstream < other.Upstream {
			return -1
		}

		return 1
	})

	for day, text := range totals.Val() {
		total, parseErr := strconv.ParseInt(text, 10, 64)
		if parseErr != nil {
			return state.Snapshot{}, humane.Wrap(parseErr, "The total of a day is damaged.", "Check that all replicas run compatible versions.")
		}

		snapshot.Totals[day] = cost.Micros(total)
	}

	return snapshot, nil
}
