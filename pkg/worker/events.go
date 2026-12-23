package worker

import (
	"context"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// batch is how many events are stored at once.
	batch = 500

	// patience is how long to wait for an event. It must stay well below
	// the timeouts of connections to Redis.
	patience = 2 * time.Second
)

// Ingest stores the next events. It returns how many there were. Events that
// can't be stored come again, and storing one twice changes nothing.
func (worker *Worker) Ingest(ctx context.Context) (int, humane.Error) {
	events, eventsErr := worker.jobs.Events(ctx, worker.name, batch, patience)
	if eventsErr != nil || len(events) == 0 {
		return 0, eventsErr
	}

	if ingestErr := worker.database.Ingest(ctx, events); ingestErr != nil {
		return 0, humane.Wrap(ingestErr, "Usage events can't be stored.", "They wait in Redis. Check the connection to Postgres.")
	}

	identifiers := make([]string, 0, len(events))
	for _, event := range events {
		identifiers = append(identifiers, event.ID)
	}

	return len(events), worker.jobs.Acknowledge(ctx, identifiers)
}

// breakBatch is how many breaks are stored at once.
const breakBatch = 500

// StoreBreaks copies the times a model was taken out at an upstream from
// Redis to Postgres. Replicas write them to Redis, since they have no login
// at Postgres. Two workers may copy the same ones, which changes nothing.
func (worker *Worker) StoreBreaks(ctx context.Context) humane.Error {
	for ctx.Err() == nil {
		breaks, readErr := worker.jobs.Breaks(ctx, breakBatch)
		if readErr != nil || len(breaks) == 0 {
			return readErr
		}

		if saveErr := worker.database.SaveBreaks(ctx, breaks); saveErr != nil {
			return humane.Wrap(saveErr, "The history of the upstreams can't be stored.", "It waits in Redis. Check the connection to Postgres.")
		}

		identifiers := make([]string, 0, len(breaks))
		for _, taken := range breaks {
			identifiers = append(identifiers, taken.ID)
		}

		if forgetErr := worker.jobs.ForgetBreaks(ctx, identifiers); forgetErr != nil {
			return forgetErr
		}
	}

	return nil
}

// refusalKeep is how long the count of a minute stays in Redis. A replica
// that couldn't reach Redis sends a minute again for a few minutes after
// it ended, and its last word has to be copied before the minute goes.
const refusalKeep = 15 * time.Minute

// StoreRefusals copies the counts of refused requests from Redis to
// Postgres. Every count is a total, so two workers that copy the same ones
// change nothing.
func (worker *Worker) StoreRefusals(ctx context.Context) humane.Error {
	refusals, readErr := worker.jobs.Refusals(ctx)
	if readErr != nil || len(refusals) == 0 {
		return readErr
	}

	if saveErr := worker.database.SaveRefusals(ctx, refusals); saveErr != nil {
		return humane.Wrap(saveErr, "The counts of refused requests can't be stored.", "They wait in Redis. Check the connection to Postgres.")
	}

	return worker.jobs.ForgetRefusals(ctx, worker.clock().Add(-refusalKeep))
}

// ingestAll goes on until there is nothing left or something fails.
func (worker *Worker) ingestAll(ctx context.Context) humane.Error {
	for ctx.Err() == nil {
		if count, ingestErr := worker.Ingest(ctx); ingestErr != nil || count == 0 {
			return ingestErr
		}
	}

	return nil
}

// maintain also deletes stored content whose time has ended. It does so
// whatever `store.content` says now: content that was stored while it was on
// must still end after it was turned off.
func (worker *Worker) maintain(ctx context.Context) humane.Error {
	if expireErr := worker.database.ExpireContent(ctx, worker.clock()); expireErr != nil {
		return expireErr
	}

	if keep := worker.settings.Store.KeepRefusals; keep > 0 {
		if expireErr := worker.database.ExpireDenials(ctx, worker.clock().Add(-keep)); expireErr != nil {
			return expireErr
		}
	}

	if expireErr := worker.database.ExpireStops(ctx, worker.clock()); expireErr != nil {
		return expireErr
	}

	if expireErr := worker.database.ExpireClientGrants(ctx, worker.clock()); expireErr != nil {
		return expireErr
	}

	if keep := worker.settings.MCP.KeepCalls; keep > 0 {
		if expireErr := worker.database.ExpireCalls(ctx, worker.clock().Add(-keep)); expireErr != nil {
			return expireErr
		}
	}

	return worker.database.Maintain(ctx, worker.clock(), worker.settings.Store.KeepEvents)
}

const (
	// contentInterval is how often the content of requests is copied.
	contentInterval = 2 * time.Second

	// contentBatch is how many requests' content one step copies. Each can
	// be large.
	contentBatch = 20
)

// StoreContent copies what requests carried from Redis to Postgres, where
// `store.content` is on. Two workers may copy the same ones, which changes
// nothing. With the setting off, what still waits is thrown away.
func (worker *Worker) StoreContent(ctx context.Context) humane.Error {
	for ctx.Err() == nil {
		waiting, readErr := worker.contents.Waiting(ctx, contentBatch)
		if readErr != nil || len(waiting) == 0 {
			return readErr
		}

		if saveErr := worker.saveContent(ctx, waiting); saveErr != nil {
			return saveErr
		}
	}

	return nil
}

// saveContent stores one batch and takes it out of Redis.
func (worker *Worker) saveContent(ctx context.Context, waiting []state.Kept) humane.Error {
	identifiers, contents := make([]string, 0, len(waiting)), make([]state.Content, 0, len(waiting))

	for _, kept := range waiting {
		identifiers = append(identifiers, kept.ID)

		// An entry nobody could read has no request.
		if kept.Content.RequestID != "" {
			contents = append(contents, kept.Content)
		}
	}

	if worker.settings.Store.StoresContent() && len(contents) > 0 {
		now := worker.clock()

		if saveErr := worker.database.SaveContent(ctx, contents, now, now.Add(worker.settings.Store.KeepContent)); saveErr != nil {
			return humane.Wrap(saveErr, "The content of requests can't be stored.", "It waits in Redis, which keeps the last thousand. Check the connection to Postgres.")
		}
	}

	return worker.contents.Forget(ctx, identifiers)
}

// StoreCalls copies the records of tool calls from Redis to Postgres. Two
// workers may copy the same ones, which changes nothing.
func (worker *Worker) StoreCalls(ctx context.Context) humane.Error {
	for ctx.Err() == nil {
		waiting, readErr := worker.calls.WaitingCalls(ctx, denialBatch)
		if readErr != nil || len(waiting) == 0 {
			return readErr
		}

		identifiers, calls := make([]string, 0, len(waiting)), make([]state.ToolCall, 0, len(waiting))

		for _, kept := range waiting {
			identifiers = append(identifiers, kept.ID)

			// An entry nobody could read names no call.
			if kept.Call.ID != "" {
				calls = append(calls, kept.Call)
			}
		}

		if saveErr := worker.database.SaveCalls(ctx, calls); saveErr != nil {
			return humane.Wrap(saveErr, "The records of tool calls can't be stored.", "They wait in Redis, which keeps the last hundred thousand. Check the connection to Postgres.")
		}

		if forgetErr := worker.calls.ForgetCalls(ctx, identifiers); forgetErr != nil {
			return forgetErr
		}
	}

	return nil
}

// denialBatch is how many refusals one step copies.
const denialBatch = 500

// StoreDenials copies why requests were refused from Redis to Postgres.
// Two workers may copy the same ones, which changes nothing.
func (worker *Worker) StoreDenials(ctx context.Context) humane.Error {
	for ctx.Err() == nil {
		waiting, readErr := worker.denials.WaitingDenials(ctx, denialBatch)
		if readErr != nil || len(waiting) == 0 {
			return readErr
		}

		identifiers, denials := make([]string, 0, len(waiting)), make([]state.Denial, 0, len(waiting))

		for _, kept := range waiting {
			identifiers = append(identifiers, kept.ID)

			// An entry nobody could read has no request.
			if kept.Denial.RequestID != "" {
				denials = append(denials, kept.Denial)
			}
		}

		if saveErr := worker.database.SaveDenials(ctx, denials); saveErr != nil {
			return humane.Wrap(saveErr, "Why requests were refused can't be stored.", "It waits in Redis, which keeps the last ten thousand. Check the connection to Postgres.")
		}

		if forgetErr := worker.denials.ForgetDenials(ctx, identifiers); forgetErr != nil {
			return forgetErr
		}
	}

	return nil
}
