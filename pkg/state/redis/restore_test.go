package redis_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/grace"
)

// TestRequestsWhileRedisIsRestored runs requests on an empty Redis while a
// worker fills it, in every order the two can meet: answered before, during
// and after. A replica works from memory until the state is complete and
// settles what waited afterwards, from its loop and, when it stops, from a
// last flush that runs next to the loop. Whatever the order, every request
// has to end as exactly one usage event with its cost, and the spend has to
// be the sum.
func TestRequestsWhileRedisIsRestored(t *testing.T) {
	const (
		rounds   = 40
		requests = 24
		spent    = cost.Micros(7)
	)

	for round := range rounds {
		store, _, client := newStore(t)

		// newStore restored the state. Take that back: the replica starts on
		// an empty Redis, with nothing but its lease.
		if deleteErr := client.Del(t.Context(), "aigw:ready").Err(); deleteErr != nil {
			t.Fatal(deleteErr)
		}

		weekly := state.Budget{Name: "weekly", Limit: 1 << 40, Start: time.Now().Unix() - 100, End: time.Now().Unix() + 86400}
		replica := grace.New(store, func() map[string]string { return nil }, otelzap.New(zap.NewNop()))

		ctx, stop := context.WithCancel(t.Context())

		var background sync.WaitGroup

		// The loop of a replica, faster than the real one.
		background.Go(func() {
			for ctx.Err() == nil {
				_ = replica.Flush(ctx)

				time.Sleep(time.Millisecond)
			}
		})

		// The worker, some time into the requests.
		background.Go(func() {
			time.Sleep(time.Duration(rand.IntN(4000)) * time.Microsecond)

			if restoreErr := store.Restore(ctx, state.Restored{}); restoreErr != nil {
				t.Error(restoreErr.Display())
			}
		})

		var asking sync.WaitGroup

		for index := range requests {
			asking.Go(func() {
				time.Sleep(time.Duration(rand.IntN(5000)) * time.Microsecond)

				begin := start(fmt.Sprintf("round-%d-request-%d", round, index), func(begin *state.Start) { begin.Budgets = []state.Budget{weekly} })

				started, startErr := replica.Start(ctx, begin)
				if startErr != nil || started.Verdict != state.VerdictOK {
					t.Errorf("start = %+v, %v", started, startErr)

					return
				}

				event := begin.Event
				event.Cost, event.Kind = spent, state.KindFinal
				event.Upstream, event.ModelID = begin.Candidates[started.Candidate].Upstream, begin.Candidates[started.Candidate].ModelID

				if settleErr := replica.Settle(ctx, state.Settlement{Replica: begin.Replica, Event: event, Budgets: begin.Budgets, Healthy: true}); settleErr != nil {
					t.Error(settleErr.Display())
				}
			})
		}

		asking.Wait()

		// The replica stops: its last flush runs while the loop still does.
		deadline := time.Now().Add(10 * time.Second)
		for replica.Waiting() > 0 && time.Now().Before(deadline) {
			_ = replica.Flush(ctx)
		}

		stop()
		background.Wait()

		if waiting := replica.Waiting(); waiting != 0 {
			t.Fatalf("round %d: %d settlements still wait", round, waiting)
		}

		counted := map[string]cost.Micros{}

		for {
			events, eventsErr := store.Events(t.Context(), "w1", 100, time.Millisecond)
			if eventsErr != nil {
				t.Fatal(eventsErr.Display())
			}

			identifiers := make([]string, 0, len(events))
			for _, event := range events {
				counted[event.Event.RequestID] += event.Difference
				identifiers = append(identifiers, event.ID)
			}

			if ackErr := store.Acknowledge(t.Context(), identifiers); ackErr != nil {
				t.Fatal(ackErr.Display())
			}

			if waiting, _, _ := store.Backlog(t.Context()); waiting == 0 {
				break
			}
		}

		if len(counted) != requests {
			t.Fatalf("round %d: %d of %d requests have a usage event", round, len(counted), requests)
		}

		for id, charged := range counted {
			if charged != spent {
				t.Fatalf("round %d: %s was charged %d, want %d", round, id, charged, spent)
			}
		}

		states, readErr := store.Budgets(t.Context(), "u:1", []state.Budget{weekly}, time.Now())
		if readErr != nil || states[0].Spent != requests*spent {
			t.Fatalf("round %d: spent = %+v, %v, want %d", round, states, readErr, requests*spent)
		}

		_ = store.Close()
	}
}
