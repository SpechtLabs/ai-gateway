package redis_test

import (
	"os"
	"strconv"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/redis"
	"github.com/spechtlabs/ai-gateway/pkg/state/redis/redistest"
)

// BenchmarkStartAndSettle is the two calls every request makes, against the
// test Valkey: two budgets, two candidates and a measured cost.
func BenchmarkStartAndSettle(b *testing.B) {
	address := os.Getenv("AIGW_TEST_REDIS")
	if address == "" {
		address = "localhost:6381"
	}

	client := goredis.NewClient(&goredis.Options{Addr: address})
	defer func() { _ = client.Close() }()

	if pingErr := client.Ping(b.Context()).Err(); pingErr != nil {
		b.Skip("no test Valkey, start it with `mise run test:up`")
	}

	redistest.Alone(b, address)

	if flushErr := client.FlushDB(b.Context()).Err(); flushErr != nil {
		b.Fatal(flushErr)
	}

	store := redis.New(redis.Settings{Address: address})
	defer func() { _ = store.Close() }()

	if readyErr := store.Restore(b.Context(), state.Restored{}); readyErr != nil {
		b.Fatal(readyErr.Display())
	}

	if renewErr := store.Renew(b.Context(), "r1", time.Hour); renewErr != nil {
		b.Fatal(renewErr.Display())
	}

	budgets := []state.Budget{
		{Name: "weekly", Limit: 1 << 40, Start: time.Now().Unix() - 100, End: time.Now().Unix() + 86400},
		{Name: "session", Limit: 1 << 40, Duration: 18000},
	}

	b.ReportAllocs()

	for turn := 0; b.Loop(); turn++ {
		begin := start("bench-"+strconv.Itoa(turn), func(begin *state.Start) { begin.Budgets = budgets })

		started, startErr := store.Start(b.Context(), begin)
		if startErr != nil {
			b.Fatal(startErr.Display())
		}

		event := begin.Event
		event.Cost, event.Kind = 1234, state.KindFinal
		event.Upstream, event.ModelID = begin.Candidates[started.Candidate].Upstream, begin.Candidates[started.Candidate].ModelID

		settlement := state.Settlement{Replica: begin.Replica, Event: event, Budgets: budgets, Healthy: true}
		if settleErr := store.Settle(b.Context(), settlement); settleErr != nil {
			b.Fatal(settleErr.Display())
		}
	}

	b.StopTimer()

	if flushErr := client.FlushDB(b.Context()).Err(); flushErr != nil {
		b.Fatal(flushErr)
	}
}
