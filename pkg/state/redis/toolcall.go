package redis

import (
	"context"
	"encoding/json"

	"github.com/redis/go-redis/v9"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	keyCalls = "aigw:mcp-calls"

	// maxWaitingCalls is how many tool calls Redis holds for the workers.
	// Each is a few hundred bytes, so this is some tens of megabytes at
	// most. A worker takes them every few seconds: the bound is for the
	// time no worker runs.
	maxWaitingCalls = 100_000
)

var _ state.Calls = (*Store)(nil)

// KeepCall implements state.Calls.
func (store *Store) KeepCall(ctx context.Context, call state.ToolCall) humane.Error {
	encoded, encodeErr := json.Marshal(call)
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "The record of a tool call could not be written.", "Report this as a bug.")
	}

	addErr := store.client.XAdd(ctx, &redis.XAddArgs{Stream: keyCalls, MaxLen: maxWaitingCalls, Approx: true, Values: []any{"call", encoded}}).Err()
	if addErr != nil {
		return humane.Wrap(addErr, "The record of a tool call could not be handed to the workers.", advice)
	}

	return nil
}

// WaitingCalls implements state.Calls.
func (store *Store) WaitingCalls(ctx context.Context, count int64) ([]state.KeptCall, humane.Error) {
	messages, readErr := store.client.XRangeN(ctx, keyCalls, "-", "+", count).Result()
	if readErr != nil {
		return nil, humane.Wrap(readErr, "The waiting records of tool calls could not be read.", advice)
	}

	waiting := make([]state.KeptCall, 0, len(messages))

	for _, message := range messages {
		kept := state.KeptCall{ID: message.ID}

		// An entry nobody can read is returned empty, so that it is
		// forgotten instead of read again forever.
		text, _ := message.Values["call"].(string)
		_ = json.Unmarshal([]byte(text), &kept.Call)

		waiting = append(waiting, kept)
	}

	return waiting, nil
}

// ForgetCalls implements state.Calls.
func (store *Store) ForgetCalls(ctx context.Context, identifiers []string) humane.Error {
	if len(identifiers) == 0 {
		return nil
	}

	if deleteErr := store.client.XDel(ctx, keyCalls, identifiers...).Err(); deleteErr != nil {
		return humane.Wrap(deleteErr, "The stored records of tool calls could not be removed from Redis.", advice)
	}

	return nil
}
