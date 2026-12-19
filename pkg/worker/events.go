package worker

import (
	"context"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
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

// ingestAll goes on until there is nothing left or something fails.
func (worker *Worker) ingestAll(ctx context.Context) humane.Error {
	for ctx.Err() == nil {
		if count, ingestErr := worker.Ingest(ctx); ingestErr != nil || count == 0 {
			return ingestErr
		}
	}

	return nil
}

func (worker *Worker) number(ctx context.Context) humane.Error {
	_, numberErr := worker.database.Number(ctx)

	return numberErr
}

func (worker *Worker) maintain(ctx context.Context) humane.Error {
	return worker.database.Maintain(ctx, worker.clock(), worker.settings.Store.KeepEvents)
}
