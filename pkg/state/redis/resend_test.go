package redis_test

import (
	"bytes"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/redis"
)

// losesOneAnswer stands between a store and the test Valkey. It delivers
// everything except the answer to the first command that contains the mark:
// there it closes the connection, so that the client sends the command
// again although it ran.
func losesOneAnswer(t *testing.T, mark string) (string, *atomic.Int64) {
	t.Helper()

	target := os.Getenv("AIGW_TEST_REDIS")
	if target == "" {
		target = "localhost:6381"
	}

	listener, listenErr := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if listenErr != nil {
		t.Fatal(listenErr)
	}

	t.Cleanup(func() { _ = listener.Close() })

	var lost atomic.Int64

	go func() {
		for {
			client, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}

			server, dialErr := (&net.Dialer{}).DialContext(t.Context(), "tcp", target)
			if dialErr != nil {
				_ = client.Close()

				return
			}

			go relay(client, server, []byte(mark), &lost)
		}
	}()

	return listener.Addr().String(), &lost
}

func relay(client, server net.Conn, mark []byte, lost *atomic.Int64) {
	var marked atomic.Bool

	go func() {
		defer func() { _ = server.Close() }()

		buffer := make([]byte, 64<<10)

		for {
			count, readErr := client.Read(buffer)
			if readErr != nil {
				return
			}

			marked.Store(bytes.Contains(buffer[:count], mark))

			if _, writeErr := server.Write(buffer[:count]); writeErr != nil {
				return
			}
		}
	}()

	defer func() { _ = client.Close() }()

	buffer := make([]byte, 64<<10)

	for {
		count, readErr := server.Read(buffer)
		if readErr != nil {
			return
		}

		// The first try sends only the hash of the script, which the server
		// may not know yet. Then nothing ran.
		ran := !bytes.HasPrefix(buffer[:count], []byte("-NOSCRIPT"))
		if marked.Load() && ran && lost.CompareAndSwap(0, 1) {
			return
		}

		if _, writeErr := client.Write(buffer[:count]); writeErr != nil {
			return
		}
	}
}

// A connection that breaks after a command ran makes the client send it
// again. Neither a slot nor money may count twice.
func TestAnswerGetsLost(t *testing.T) {
	weekly := state.Budget{Name: "weekly", Limit: 1000, Start: time.Now().Unix() - 100, End: time.Now().Unix() + 86400}

	t.Run("a start", func(t *testing.T) {
		direct, now, client := newStore(t)
		address, lost := losesOneAnswer(t, `"candidates"`)

		store := redis.New(redis.Settings{Address: address}, redis.WithClock(now.Now))
		defer func() { _ = store.Close() }()

		quota := state.Candidate{Upstream: "a", ModelID: "m", Pool: &state.Pool{Limit: 1000, Output: 200, NewUntil: 0.8, RunningUntil: 0.95}}
		begin := start("q1", func(begin *state.Start) {
			begin.Budgets, begin.Candidates = []state.Budget{weekly}, []state.Candidate{quota}
		})
		started := mustStart(t, store, begin)

		if lost.Load() != 1 {
			t.Fatal("no answer was lost, so this test proves nothing")
		}

		settle(t, direct, begin, started, 10, state.KindFinal, 30)

		if left, _ := client.Exists(t.Context(), "aigw:concurrent:u:1").Result(); left != 0 {
			t.Error("the person still holds a slot after the only request ended")
		}

		health, healthErr := direct.Health(t.Context(), []state.Candidate{quota}, now.Now())
		if healthErr != nil || health[0].Used != 30 {
			t.Errorf("health = %+v, %v, want the 30 tokens the request used", health, healthErr)
		}
	})

	t.Run("a grant", func(t *testing.T) {
		direct, now, _ := newStore(t)
		address, lost := losesOneAnswer(t, `"amount"`)

		store := redis.New(redis.Settings{Address: address}, redis.WithClock(now.Now))
		defer func() { _ = store.Close() }()

		end, grantErr := store.Grant(t.Context(), "u:1", weekly, 100, now.Now())
		if grantErr != nil || end.Unix() != weekly.End {
			t.Fatalf("grant ends %v: %v", end, grantErr)
		}

		if lost.Load() != 1 {
			t.Fatal("no answer was lost, so this test proves nothing")
		}

		granted := func() cost.Micros {
			states, readErr := direct.Budgets(t.Context(), "u:1", []state.Budget{weekly}, now.Now())
			if readErr != nil {
				t.Fatal(readErr.Display())
			}

			return states[0].Granted
		}

		if got := granted(); got != 100 {
			t.Errorf("granted %d, want 100", got)
		}

		// Granting the same amount a second time on purpose does count.
		if _, againErr := direct.Grant(t.Context(), "u:1", weekly, 100, now.Now()); againErr != nil || granted() != 200 {
			t.Errorf("after a second grant %d, %v, want 200", granted(), againErr)
		}
	})
}

// A request that is taken back leaves nothing behind.
func TestTakeBack(t *testing.T) {
	store, now, client := newStore(t)

	begin := start("q1", func(begin *state.Start) {
		begin.Budgets = []state.Budget{{Name: "weekly", Limit: 1000, Start: now.Now().Unix() - 100, End: now.Now().Unix() + 86400}}
	})
	mustStart(t, store, begin)

	// The second one finds nothing, which is fine.
	for range 2 {
		if backErr := store.TakeBack(t.Context(), begin); backErr != nil {
			t.Fatal(backErr.Display())
		}
	}

	if left, _ := client.Exists(t.Context(), "aigw:concurrent:u:1", "aigw:inflight:r1").Result(); left != 0 {
		t.Errorf("%d keys of the request are left", left)
	}
}

// A Redis that takes connections and never answers must not hold a request.
func TestSilentRedis(t *testing.T) {
	t.Parallel()

	listener, listenErr := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if listenErr != nil {
		t.Fatal(listenErr)
	}
	defer func() { _ = listener.Close() }()

	go func() {
		for {
			connection, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}

			go func() { _, _ = io.Copy(io.Discard, connection) }()
		}
	}()

	store := redis.New(redis.Settings{Address: listener.Addr().String()})
	defer func() { _ = store.Close() }()

	cases := []struct {
		name string
		call func(t *testing.T) error
	}{
		{name: "start", call: func(t *testing.T) error {
			t.Helper()
			_, callErr := store.Start(t.Context(), start("q1", nil))

			return callErr
		}},
		{name: "auto model", call: func(t *testing.T) error {
			t.Helper()
			_, callErr := store.SessionModel(t.Context(), "u:1", "s1", "opus")

			return callErr
		}},
		{name: "lease", call: func(t *testing.T) error { t.Helper(); return store.Renew(t.Context(), "r1", time.Minute) }},
		{name: "snapshot", call: func(t *testing.T) error {
			t.Helper()
			_, callErr := store.Snapshot(t.Context())

			return callErr
		}},
		{name: "document", call: func(t *testing.T) error {
			t.Helper()
			_, callErr := store.Published(t.Context(), state.DocumentPolicies)

			return callErr
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			begun := time.Now()

			if callErr := tc.call(t); callErr == nil {
				t.Error("a silent Redis answered")
			}

			if took := time.Since(begun); took > 3*time.Second {
				t.Errorf("it took %s", took.Round(time.Millisecond))
			}
		})
	}
}

// How long Redis remembers a charge has to cover the time in which the log
// can be imported.
func TestLateSettleIsRemembered(t *testing.T) {
	cases := []struct {
		name    string
		late    bool
		atLeast time.Duration
		atMost  time.Duration
	}{
		{name: "settled at its end", atLeast: 30 * time.Minute, atMost: 2 * time.Hour},
		{name: "settled late", late: true, atLeast: state.ImportWithin, atMost: state.ImportWithin + 2*time.Hour},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, _, client := newStore(t)

			event := start("q1", nil).Event
			event.Cost, event.Kind, event.Upstream, event.ModelID = 5, state.KindFinal, "a", "m"

			if settleErr := store.Settle(t.Context(), state.Settlement{Replica: "r1", Event: event, Late: tc.late}); settleErr != nil {
				t.Fatal(settleErr.Display())
			}

			left, _ := client.TTL(t.Context(), "aigw:settled:q1").Result()
			if left < tc.atLeast || left > tc.atMost {
				t.Errorf("remembered for %s, want %s to %s", left, tc.atLeast, tc.atMost)
			}
		})
	}
}

// A worker estimates a request whose replica vanished. When the replica
// returns with the same cost, its event still has the facts.
func TestRealEventAtTheEstimatedCost(t *testing.T) {
	store, _, _ := newStore(t)

	begin := start("q1", nil)
	started := mustStart(t, store, begin)
	settle(t, store, begin, started, 50, state.KindEstimated, 0)
	settle(t, store, begin, started, 50, state.KindFinal, 0)
	settle(t, store, begin, started, 50, state.KindFinal, 0) // a repeat

	_, _ = store.Events(t.Context(), "w1", 10, time.Millisecond)

	events, readErr := store.Events(t.Context(), "w1", 10, 10*time.Millisecond)
	if readErr != nil || len(events) != 2 || events[1].Event.Kind != state.KindFinal || events[1].Difference != 0 {
		t.Errorf("events = %+v, %v, want the estimate and the real one", events, readErr)
	}
}

// Two workers can both find Redis empty. The slower one read Postgres
// earlier than what was spent since.
func TestSecondRestoreChangesNothing(t *testing.T) {
	store, now, client := newStore(t)
	client.FlushDB(t.Context())

	begun, end := now.Now().Unix()-10, now.Now().Unix()+50
	budgets := []state.Budget{{Name: "weekly", Limit: 1000, Start: begun, End: end}}
	restored := func(spent cost.Micros) state.Restored {
		return state.Restored{Spends: []state.Spend{{User: "u:1", Charge: state.Charge{Budget: "weekly", Start: begun, End: end}, Spent: spent}}}
	}

	for _, spent := range []cost.Micros{120, 40} {
		if restoreErr := store.Restore(t.Context(), restored(spent)); restoreErr != nil {
			t.Fatal(restoreErr.Display())
		}
	}

	if states, readErr := store.Budgets(t.Context(), "u:1", budgets, now.Now()); readErr != nil || states[0].Spent != 120 {
		t.Errorf("spent %+v, %v, want the 120 of the first restore", states, readErr)
	}
}

// An answer to a request from before the break says nothing about the
// provider after it.
func TestOldRequestEndsNoBreak(t *testing.T) {
	cases := []struct {
		name       string
		startedAgo time.Duration
		wantClosed bool
	}{
		{name: "started before the break", startedAgo: time.Minute},
		{name: "started after it", startedAgo: 0, wantClosed: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, clock, client := newStore(t)

			failure := state.Failure{Upstream: "a", ModelID: "m", Model: "opus", Kind: state.FailureServer, OpenAfter: 1, OpenFor: time.Minute, Status: 500}
			if failErr := store.Fail(t.Context(), failure); failErr != nil {
				t.Fatal(failErr.Display())
			}

			client.Del(t.Context(), "aigw:open:a:m")

			begin := start("q1", func(begin *state.Start) { begin.Event.StartedAt = clock.Now().Add(-tc.startedAgo) })
			settle(t, store, begin, mustStart(t, store, begin), 1, state.KindFinal, 0)

			breaks, readErr := store.Breaks(t.Context(), 10)
			if readErr != nil || (len(breaks) == 2) != tc.wantClosed {
				t.Errorf("breaks = %+v, %v, want closed = %v", breaks, readErr, tc.wantClosed)
			}
		})
	}
}

// The key of a session window lives as long as the window it was opened
// for, also when the configuration made windows shorter since.
func TestShorterSessionWindow(t *testing.T) {
	store, now, _ := newStore(t)

	long := state.Budget{Name: "session", Limit: 100, Duration: 3600}
	begin := start("q1", func(begin *state.Start) { begin.Budgets = []state.Budget{long} })
	settle(t, store, begin, mustStart(t, store, begin), 100, state.KindFinal, 0)

	now.Add(10 * time.Minute)

	short := long
	short.Duration = 60

	started := mustStart(t, store, start("q2", func(begin *state.Start) { begin.Budgets = []state.Budget{short} }))
	if started.Verdict != state.VerdictOK || started.Budgets[0].Spent != 0 {
		t.Errorf("start after the shorter window ended = %+v", started)
	}
}

// Before a worker filled Redis nobody knows the open session window, and
// the snapshot says that it knows nothing.
func TestEmptyRedis(t *testing.T) {
	store, now, client := newStore(t)

	if full, readErr := store.Snapshot(t.Context()); readErr != nil || full.Incomplete {
		t.Fatalf("snapshot = %+v, %v", full, readErr)
	}

	client.Del(t.Context(), "aigw:ready")

	if empty, readErr := store.Snapshot(t.Context()); readErr != nil || !empty.Incomplete {
		t.Errorf("snapshot of an empty Redis = %+v, %v", empty, readErr)
	}

	if _, grantErr := store.Grant(t.Context(), "u:1", state.Budget{Name: "session", Limit: 100, Duration: 3600}, 50, now.Now()); grantErr == nil {
		t.Error("a grant on an empty Redis was taken")
	}
}
