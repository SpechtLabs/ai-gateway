package redis

import (
	"context"
	"encoding/json"

	"github.com/redis/go-redis/v9"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	keyDenials = "aigw:denials"

	// maxWaitingDenials is how many refusals Redis holds for the workers.
	// Each is a few hundred bytes. Somebody who sends refused requests in a
	// loop pushes out older refusals and nothing else.
	maxWaitingDenials = 10_000
)

var _ state.Denials = (*Store)(nil)

// KeepDenial implements state.Denials.
func (store *Store) KeepDenial(ctx context.Context, refusal state.Denial) humane.Error {
	encoded, encodeErr := json.Marshal(refusal)
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "A refusal could not be written.", "Report this as a bug.")
	}

	addErr := store.client.XAdd(ctx, &redis.XAddArgs{Stream: keyDenials, MaxLen: maxWaitingDenials, Approx: true, Values: []any{"refusal", encoded}}).Err()
	if addErr != nil {
		return humane.Wrap(addErr, "A refusal could not be handed to the workers.", advice)
	}

	return nil
}

// WaitingDenials implements state.Denials.
func (store *Store) WaitingDenials(ctx context.Context, count int64) ([]state.KeptDenial, humane.Error) {
	messages, readErr := store.client.XRangeN(ctx, keyDenials, "-", "+", count).Result()
	if readErr != nil {
		return nil, humane.Wrap(readErr, "The waiting refusals could not be read.", advice)
	}

	waiting := make([]state.KeptDenial, 0, len(messages))

	for _, message := range messages {
		kept := state.KeptDenial{ID: message.ID}

		// An entry nobody can read is returned empty, so that it is
		// forgotten instead of read again forever.
		text, _ := message.Values["refusal"].(string)
		_ = json.Unmarshal([]byte(text), &kept.Denial)

		waiting = append(waiting, kept)
	}

	return waiting, nil
}

// ForgetDenials implements state.Denials.
func (store *Store) ForgetDenials(ctx context.Context, identifiers []string) humane.Error {
	if len(identifiers) == 0 {
		return nil
	}

	if deleteErr := store.client.XDel(ctx, keyDenials, identifiers...).Err(); deleteErr != nil {
		return humane.Wrap(deleteErr, "The stored refusals could not be removed from Redis.", advice)
	}

	return nil
}
