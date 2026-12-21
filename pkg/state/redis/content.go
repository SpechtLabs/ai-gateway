package redis

import (
	"context"
	"encoding/json"

	"github.com/redis/go-redis/v9"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	keyContent = "aigw:content"

	// maxWaitingContent is how many requests' content Redis holds for the
	// workers. With the largest bodies the configuration allows this is a
	// lot of memory, so a worker that is away for long loses the oldest
	// content instead of filling Redis, which every request depends on.
	maxWaitingContent = 1000
)

var _ state.Contents = (*Store)(nil)

// Keep implements state.Contents.
func (store *Store) Keep(ctx context.Context, content state.Content) humane.Error {
	encoded, encodeErr := json.Marshal(content)
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "The content of a request could not be written.", "Report this as a bug.")
	}

	addErr := store.client.XAdd(ctx, &redis.XAddArgs{Stream: keyContent, MaxLen: maxWaitingContent, Approx: true, Values: []any{"content", encoded}}).Err()
	if addErr != nil {
		return humane.Wrap(addErr, "The content of a request could not be handed to the workers.", advice)
	}

	return nil
}

// Waiting implements state.Contents.
func (store *Store) Waiting(ctx context.Context, count int64) ([]state.Kept, humane.Error) {
	messages, readErr := store.client.XRangeN(ctx, keyContent, "-", "+", count).Result()
	if readErr != nil {
		return nil, humane.Wrap(readErr, "The waiting content could not be read.", advice)
	}

	waiting := make([]state.Kept, 0, len(messages))

	for _, message := range messages {
		kept := state.Kept{ID: message.ID}

		// An entry nobody can read is returned empty, so that it is
		// forgotten instead of read again forever.
		text, _ := message.Values["content"].(string)
		_ = json.Unmarshal([]byte(text), &kept.Content)

		waiting = append(waiting, kept)
	}

	return waiting, nil
}

// Forget implements state.Contents.
func (store *Store) Forget(ctx context.Context, identifiers []string) humane.Error {
	if len(identifiers) == 0 {
		return nil
	}

	if deleteErr := store.client.XDel(ctx, keyContent, identifiers...).Err(); deleteErr != nil {
		return humane.Wrap(deleteErr, "The stored content could not be removed from Redis.", advice)
	}

	return nil
}
