package redis_test

import (
	"testing"
	"time"

	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/id"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
	"github.com/spechtlabs/ai-gateway/pkg/worker"
)

// TestRestoreCountsWhatWaits loses only the mark that Redis is complete,
// while usage events are in every state they can be in: stored and gone
// from Redis, stored and still there because the acknowledgment was lost,
// handed to a worker that never stored them, and not read by anyone. The
// worker then fills Redis from Postgres, and the spend has to be the sum of
// all of them, each once. Before, it was what Postgres had, and the budget
// forgot what the waiting requests cost.
func TestRestoreCountsWhatWaits(t *testing.T) {
	shared, _, client := newStore(t)
	database := postgrestest.New(t)

	weekly := state.Budget{Name: "weekly", Limit: 1 << 40, Start: time.Now().Unix() - 3600, End: time.Now().Unix() + 86400}
	budgets := []state.Budget{weekly}
	day := time.Now().UTC().Format(time.DateOnly)

	charge := func(spent cost.Micros) {
		t.Helper()

		begin := start(id.New(), func(begin *state.Start) { begin.Budgets = budgets })
		settle(t, shared, begin, mustStart(t, shared, begin), spent, state.KindFinal, 0)
	}

	take := func(consumer string) []state.Charged {
		t.Helper()

		events, eventsErr := shared.Events(t.Context(), consumer, 100, time.Millisecond)
		if eventsErr != nil {
			t.Fatal(eventsErr.Display())
		}

		return events
	}

	save := func(events []state.Charged) {
		t.Helper()

		if ingestErr := database.Ingest(t.Context(), events); ingestErr != nil {
			t.Fatal(ingestErr.Display())
		}
	}

	// The stream gets its group with the first read.
	take("w1")

	// Stored and acknowledged: only Postgres has these 100.
	charge(100)

	done := take("w1")
	save(done)

	if ackErr := shared.Acknowledge(t.Context(), []string{done[0].ID}); ackErr != nil {
		t.Fatal(ackErr.Display())
	}

	// Stored, and the acknowledgment never arrived: Postgres and Redis
	// both have these 20.
	charge(20)
	save(take("w1"))

	// Handed to a worker that died before it stored them: 3.
	charge(3)

	if lost := take("w2"); len(lost) != 1 {
		t.Fatalf("the dying worker got %d events", len(lost))
	}

	// Not read by anyone: 4000.
	charge(4000)

	const want = cost.Micros(100 + 20 + 3 + 4000)

	spent := func() cost.Micros {
		t.Helper()

		states, readErr := shared.Budgets(t.Context(), "u:1", budgets, time.Now())
		if readErr != nil {
			t.Fatal(readErr.Display())
		}

		return states[0].Spent
	}

	total := func() cost.Micros {
		t.Helper()

		value, readErr := client.HGet(t.Context(), "aigw:totals", day).Int64()
		if readErr != nil {
			t.Fatal(readErr)
		}

		return cost.Micros(value)
	}

	if got := spent(); got != want {
		t.Fatalf("before anything is lost the spend is %d, want %d", got, want)
	}

	jobs := worker.New("w3", shared, &config.Config{}, otelzap.New(zap.NewNop()), worker.WithDatabase(database))

	// Twice, because a restore must not change what the next one finds.
	for attempt := range 2 {
		if deleteErr := client.Del(t.Context(), "aigw:ready").Err(); deleteErr != nil {
			t.Fatal(deleteErr)
		}

		// Nothing is charged while the state is incomplete.
		begin := start(id.New(), func(begin *state.Start) { begin.Budgets = budgets })
		event := begin.Event
		event.Cost, event.Kind = 1_000_000, state.KindFinal

		if settleErr := shared.Settle(t.Context(), state.Settlement{Replica: begin.Replica, Event: event, Budgets: budgets, Healthy: true}); settleErr == nil {
			t.Fatal("a request was charged while the state was incomplete")
		}

		if reapErr := jobs.Reap(t.Context()); reapErr != nil {
			t.Fatal(reapErr.Display())
		}

		if got := spent(); got != want {
			t.Errorf("restore %d: the spend is %d, want %d", attempt+1, got, want)
		}

		if got := total(); got != want {
			t.Errorf("restore %d: the total of the day is %d, want %d", attempt+1, got, want)
		}
	}

	// The workers catch up, and Postgres ends with the same sum.
	// The event of the dead worker is taken over after a while.
	for deadline := time.Now().Add(time.Minute); ; {
		if _, ingestErr := jobs.Ingest(t.Context()); ingestErr != nil {
			t.Fatal(ingestErr.Display())
		}

		waiting, _, backlogErr := shared.Backlog(t.Context())
		if backlogErr != nil {
			t.Fatal(backlogErr.Display())
		}

		if waiting == 0 {
			break
		}

		if time.Now().After(deadline) {
			t.Fatalf("%d events still wait", waiting)
		}
	}

	restored, restoreErr := database.Restore(t.Context(), time.Now(), nil)
	if restoreErr != nil {
		t.Fatal(restoreErr.Display())
	}

	if len(restored.Spends) != 1 || restored.Spends[0].Spent != want || restored.Totals[day] != want {
		t.Errorf("Postgres ends with %+v and %d for the day, want %d", restored.Spends, restored.Totals[day], want)
	}

	// And one more restore, now from Postgres alone.
	if deleteErr := client.Del(t.Context(), "aigw:ready").Err(); deleteErr != nil {
		t.Fatal(deleteErr)
	}

	if reapErr := jobs.Reap(t.Context()); reapErr != nil {
		t.Fatal(reapErr.Display())
	}

	if got := spent(); got != want {
		t.Errorf("after everything is stored the spend is %d, want %d", got, want)
	}
}
