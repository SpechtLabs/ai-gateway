package postgres_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// workerBatch is how many events a worker reads from Redis at once, the
// constant `batch` of pkg/worker.
const workerBatch = 500

// busy returns the events of one batch as a busy afternoon delivers them:
// some three thousand people in a few hundred sessions each minute, a
// handful of models at three providers, and now and then a request that
// was moved or failed. The stream IDs go up as in Redis.
func busy(batch int) []state.Charged {
	models := []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "gpt-6.1-sol", "gpt-6.1-mini", "claude-fable-5-2"}
	upstreams := []string{"bedrock", "foundry", "anthropic"}
	events := make([]state.Charged, workerBatch)

	for index := range events {
		number := batch*workerBatch + index
		person := (number * 7919) % 5000
		upstream := upstreams[number%len(upstreams)]

		event := state.Event{
			RequestID: fmt.Sprintf("bench-%d", number), StartedAt: noon.Add(time.Duration(number) * 2 * time.Millisecond),
			User: fmt.Sprintf("entra:%d", person), UserName: fmt.Sprintf("Person %d", person), Groups: []string{"engineering", fmt.Sprintf("team-%d", person%40)},
			Client: "claude-code", Session: fmt.Sprintf("s-%d-%d", person, number/20000), Endpoint: "/v1/messages",
			RequestedModel: "sonnet", Model: models[number%len(models)], Upstream: upstream, ModelID: "id-" + models[number%len(models)],
			Retention: "none", Status: 200, Attempts: 1, DurationMillis: 4000, FirstByteMillis: 700,
			Usage: cost.Usage{Input: 1200, Output: 400, CacheRead: 90_000}, Cost: 48_000, Kind: state.KindFinal,
			Tried: []state.Attempt{{Upstream: upstream, Status: 200, Millis: 700}},
		}

		switch {
		case number%20 == 0:
			event.Attempts = 2
			event.Tried = []state.Attempt{{Upstream: "bedrock", Kind: state.FailureRateLimit, Status: 429, Millis: 90}, {Upstream: upstream, Status: 200, Millis: 700}}
		case number%50 == 1:
			event.Status, event.Side, event.Error, event.Cost, event.Usage = 529, state.SideProvider, "upstream_529", 0, cost.Usage{}
		}

		events[index] = state.Charged{ID: fmt.Sprintf("%d-%d", noon.UnixMilli()+int64(number/100), number%100), Difference: event.Cost, Charges: []state.Charge{week}, Event: event}
	}

	return events
}

// Two workers store what Redis hands them, each its own batches. The cursor
// gives every event a number in the order it was stored, so the batches of
// the two can't overlap, and this measures what that order costs.
//
// The result that counts is events/s. A day of 5,000 people is a few
// hundred thousand events, and the peak of such a day is far below a
// hundred a second.
func BenchmarkIngest(b *testing.B) {
	settings, password := postgrestest.Empty(b)

	const workers = 2

	databases := make([]*postgres.Database, workers)
	for index := range databases {
		database, openErr := postgres.Open(b.Context(), settings, password)
		if openErr != nil {
			b.Fatal(openErr.Display())
		}

		b.Cleanup(database.Close)

		databases[index] = database
	}

	if migrateErr := databases[0].Migrate(b.Context()); migrateErr != nil {
		b.Fatal(migrateErr.Display())
	}

	next := make(chan int)
	failed := make(chan string, workers)

	var group sync.WaitGroup

	for _, database := range databases {
		group.Go(func() {
			for batch := range next {
				if ingestErr := database.Ingest(b.Context(), busy(batch)); ingestErr != nil {
					select {
					case failed <- ingestErr.Display():
					default:
					}
				}
			}
		})
	}

	b.ResetTimer()

	batches := 0
	for b.Loop() {
		next <- batches
		batches++
	}

	close(next)
	group.Wait()

	b.ReportMetric(float64(batches*workerBatch)/b.Elapsed().Seconds(), "events/s")

	select {
	case problem := <-failed:
		b.Fatal(problem)
	default:
	}
}
