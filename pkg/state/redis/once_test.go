package redis_test

import (
	"context"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/id"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
	"github.com/spechtlabs/ai-gateway/pkg/worker"
)

// TestOneSettlementSentTwice proves that a settlement which arrives twice is
// one usage row and is charged once, all the way from Redis to Postgres.
//
// Two things prevent the second one. Redis keeps `aigw:settled:<request>`
// with the cost it charged: the settle script reads and writes it in one
// step, so the second settle finds it and adds no stream entry and no spend.
// And the row in Postgres has the request ID as its key, so an event that
// came through twice anyway would be one row.
//
// The rounds take turns between three ways it happens: two settles at the
// same instant, a settle whose answer is lost so that the replica tries
// again, and both at once. Two workers store the events while this goes on.
func TestOneSettlementSentTwice(t *testing.T) {
	const spent = cost.Micros(7)

	rounds := 3000
	if testing.Short() {
		rounds = 300
	}

	shared, _, _ := newStore(t)
	database := postgrestest.New(t)

	weekly := state.Budget{Name: "weekly", Limit: 1 << 40, Start: time.Now().Unix() - 3600, End: time.Now().Unix() + 86400}

	ctx, stop := context.WithCancel(t.Context())

	var storing sync.WaitGroup

	for _, name := range []string{"w1", "w2"} {
		jobs := worker.New(name, shared, &config.Config{}, otelzap.New(zap.NewNop()), worker.WithDatabase(database))

		storing.Go(func() {
			for ctx.Err() == nil {
				if _, ingestErr := jobs.Ingest(ctx); ingestErr != nil && ctx.Err() == nil {
					t.Error(ingestErr.Display())

					return
				}
			}
		})
	}

	defer func() {
		stop()
		storing.Wait()
	}()

	for round := range rounds {
		begin := start(id.New(), func(begin *state.Start) { begin.Budgets = []state.Budget{weekly} })
		started := mustStart(t, shared, begin)

		event := begin.Event
		event.Cost, event.Kind, event.Status = spent, state.KindFinal, 200
		event.Upstream, event.ModelID = begin.Candidates[started.Candidate].Upstream, begin.Candidates[started.Candidate].ModelID
		settlement := state.Settlement{Replica: begin.Replica, Event: event, Budgets: begin.Budgets, Healthy: true}

		var (
			sending sync.WaitGroup
			gate    = make(chan struct{})
		)

		// lost sends a settle and gives up before the answer, at a moment
		// that is sometimes before Redis ran it and sometimes after. Then
		// it tries again, as a replica does.
		lost := func() {
			impatient, giveUp := context.WithTimeout(t.Context(), time.Duration(rand.IntN(400))*time.Microsecond)
			_ = shared.Settle(impatient, settlement)

			giveUp()

			if settleErr := shared.Settle(t.Context(), settlement); settleErr != nil {
				t.Error(settleErr.Display())
			}
		}

		plain := func() {
			if settleErr := shared.Settle(t.Context(), settlement); settleErr != nil {
				t.Error(settleErr.Display())
			}
		}

		senders := [][]func(){{plain, plain}, {lost}, {lost, lost, plain}}[round%3]

		for _, send := range senders {
			sending.Go(func() {
				<-gate
				send()
			})
		}

		close(gate)
		sending.Wait()
	}

	// Everything Redis has for the workers is stored.
	deadline := time.Now().Add(30 * time.Second)

	for {
		waiting, unread, backlogErr := shared.Backlog(t.Context())
		if backlogErr != nil {
			t.Fatal(backlogErr.Display())
		}

		if waiting == 0 && unread == 0 {
			break
		}

		if time.Now().After(deadline) {
			t.Fatalf("%d events wait and %d are unread", waiting, unread)
		}

		time.Sleep(10 * time.Millisecond)
	}

	stop()
	storing.Wait()

	want := cost.Micros(rounds) * spent

	states, readErr := shared.Budgets(t.Context(), "u:1", []state.Budget{weekly}, time.Now())
	if readErr != nil {
		t.Fatal(readErr.Display())
	}

	if states[0].Spent != want {
		t.Errorf("Redis counts %d, want %d for %d requests", states[0].Spent, want, rounds)
	}

	rows, sum := 0, cost.Micros(0)
	seen := map[string]bool{}

	for page := int64(0); ; {
		events, eventsErr := database.Events(t.Context(), store.EventFilter{Limit: 1000, Cursor: page})
		if eventsErr != nil {
			t.Fatal(eventsErr.Display())
		}

		for _, event := range events {
			if seen[event.RequestID] || cost.Micros(event.CostMicros) != spent {
				t.Fatalf("the row of %s is there twice or cost %d", event.RequestID, event.CostMicros)
			}

			seen[event.RequestID] = true
			rows++
			sum += cost.Micros(event.CostMicros)
			page = event.Cursor
		}

		if len(events) < 1000 {
			break
		}
	}

	if rows != rounds || sum != want {
		t.Errorf("Postgres has %d rows that cost %d, want %d and %d", rows, sum, rounds, want)
	}

	summary, summaryErr := database.Summary(t.Context(), store.SummaryFilter{GroupBy: []store.Dimension{store.DimensionUpstream}})
	if summaryErr != nil {
		t.Fatal(summaryErr.Display())
	}

	totalled, requests := cost.Micros(0), int64(0)
	for _, row := range summary {
		totalled += cost.Micros(row.CostMicros)
		requests += row.Requests
	}

	if totalled != want || requests != int64(rounds) {
		t.Errorf("the totals count %d in %d requests, want %d in %d", totalled, requests, want, rounds)
	}

	restored, restoreErr := database.Restore(t.Context(), time.Now(), nil)
	if restoreErr != nil {
		t.Fatal(restoreErr.Display())
	}

	if len(restored.Spends) != 1 || restored.Spends[0].Spent != want {
		t.Errorf("Postgres would restore %+v, want one window with %d", restored.Spends, want)
	}
}
