package redis_test

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/redis"
	"github.com/spechtlabs/ai-gateway/pkg/state/redis/redistest"
)

// clock is moved by hand.
type clock struct {
	mutex sync.Mutex
	now   time.Time
}

func (clock *clock) Now() time.Time {
	clock.mutex.Lock()
	defer clock.mutex.Unlock()

	return clock.now
}

func (clock *clock) Add(step time.Duration) {
	clock.mutex.Lock()
	defer clock.mutex.Unlock()

	clock.now = clock.now.Add(step)
}

// newStore returns a store on an empty, real Valkey. The tests of this
// package share it, so none of them runs in parallel.
func newStore(t *testing.T) (*redis.Store, *clock, *goredis.Client) {
	t.Helper()

	address := os.Getenv("AIGW_TEST_REDIS")
	if address == "" {
		address = "localhost:6381"
	}

	client := goredis.NewClient(&goredis.Options{Addr: address})
	if pingErr := client.Ping(t.Context()).Err(); pingErr != nil {
		if os.Getenv("CI") != "" {
			t.Fatal(pingErr)
		}

		t.Skip("no test Valkey, start it with `mise run test:up`")
	}

	redistest.Alone(t, address)

	if flushErr := client.FlushDB(t.Context()).Err(); flushErr != nil {
		t.Fatal(flushErr)
	}

	now := &clock{now: time.Now()}
	store := redis.New(redis.Settings{Address: address}, redis.WithClock(now.Now))

	t.Cleanup(func() { _ = store.Close(); _ = client.Close() })

	if readyErr := store.Restore(t.Context(), state.Restored{}); readyErr != nil {
		t.Fatal(readyErr.Display())
	}

	if renewErr := store.Renew(t.Context(), "r1", time.Minute); renewErr != nil {
		t.Fatal(renewErr.Display())
	}

	return store, now, client
}

func start(id string, change func(*state.Start)) state.Start {
	begin := state.Start{
		Replica: "r1", MaxConcurrent: 100, Estimate: 50, Session: "s1", Candidates: []state.Candidate{{Upstream: "a", ModelID: "m"}, {Upstream: "b", ModelID: "m"}},
		Event: state.Event{RequestID: id, User: "u:1", Model: "model", StartedAt: time.Now()},
	}
	if change != nil {
		change(&begin)
	}

	return begin
}

func mustStart(t *testing.T, store *redis.Store, begin state.Start) state.Started {
	t.Helper()

	started, startErr := store.Start(t.Context(), begin)
	if startErr != nil {
		t.Fatal(startErr.Display())
	}

	return started
}

func settle(t *testing.T, store *redis.Store, begin state.Start, started state.Started, spent cost.Micros, kind state.Kind, quota int64) {
	t.Helper()

	event := begin.Event
	event.Cost, event.Kind = spent, kind
	event.Upstream, event.ModelID = begin.Candidates[started.Candidate].Upstream, begin.Candidates[started.Candidate].ModelID

	if settleErr := store.Settle(t.Context(), state.Settlement{Replica: begin.Replica, Event: event, QuotaTokens: quota, Budgets: begin.Budgets, Healthy: true}); settleErr != nil {
		t.Fatal(settleErr.Display())
	}
}

func TestBudgets(t *testing.T) {
	store, now, _ := newStore(t)

	weekly := state.Budget{Name: "weekly", Limit: 1000, Start: now.Now().Unix() - 100, End: now.Now().Unix() + 86400}
	session := state.Budget{Name: "session", Limit: 300, Duration: 3600}
	budgets := []state.Budget{weekly, session}
	with := func(begin *state.Start) { begin.Budgets = budgets }

	first := start("q1", with)
	started := mustStart(t, store, first)

	if started.Verdict != state.VerdictOK || len(started.Budgets) != 2 || started.Budgets[0].Spent != 0 {
		t.Fatalf("first start = %+v", started)
	}

	settle(t, store, first, started, 300, state.KindFinal, 0)
	settle(t, store, first, started, 300, state.KindFinal, 0) // a repeat
	settle(t, store, first, started, 50, state.KindEstimated, 0)

	second := mustStart(t, store, start("q2", with))
	if second.Verdict != state.VerdictBudget || second.Exhausted != 1 || second.Budgets[1].Spent != 300 || second.Budgets[0].Spent != 300 {
		t.Fatalf("start over the session budget = %+v", second)
	}

	if end, grantErr := store.Grant(t.Context(), "u:1", session, 100, now.Now()); grantErr != nil || end.Unix() != second.Budgets[1].End {
		t.Fatalf("grant ends %v, want %v: %v", end.Unix(), second.Budgets[1].End, grantErr)
	}

	third := start("q3", with)
	if granted := mustStart(t, store, third); granted.Verdict != state.VerdictOK || granted.Budgets[1].Limit != 400 {
		t.Fatalf("start after the grant = %+v", granted)
	}

	// A correction after the session window closed still goes to it.
	now.Add(2 * time.Hour)
	settle(t, store, third, state.Started{}, 77, state.KindFinal, 0)

	states, readErr := store.Budgets(t.Context(), "u:1", budgets, now.Now())
	if readErr != nil || states[0].Spent != 377 {
		t.Fatalf("weekly budget = %+v, %v", states, readErr)
	}
}

func TestBlockedAndBusy(t *testing.T) {
	store, _, _ := newStore(t)
	one := func(begin *state.Start) { begin.MaxConcurrent = 1 }

	begin := start("q1", one)
	started := mustStart(t, store, begin)

	if busy := mustStart(t, store, start("q2", one)); busy.Verdict != state.VerdictBusy {
		t.Errorf("second request = %s, want busy", busy.Verdict)
	}

	settle(t, store, begin, started, 1, state.KindFinal, 0)

	if blockErr := store.Block(t.Context(), "u:1", "left the company"); blockErr != nil {
		t.Fatal(blockErr.Display())
	}

	if blocked := mustStart(t, store, start("q3", one)); blocked.Verdict != state.VerdictBlocked || blocked.Reason != "left the company" {
		t.Errorf("blocked user = %+v", blocked)
	}

	if unblockErr := store.Unblock(t.Context(), "u:1"); unblockErr != nil {
		t.Fatal(unblockErr.Display())
	}

	if again := mustStart(t, store, start("q4", one)); again.Verdict != state.VerdictOK {
		t.Errorf("unblocked user = %s", again.Verdict)
	}
}

// A single failure moves one request. Only an upstream that is out moves the
// session.
func TestFailover(t *testing.T) {
	store, _, client := newStore(t)

	begin := start("q1", nil)
	if started := mustStart(t, store, begin); started.Candidate != 0 {
		t.Fatalf("first choice = %d", started.Candidate)
	}

	fail := func() {
		if failErr := store.Fail(t.Context(), state.Failure{Upstream: "a", ModelID: "m", Kind: state.FailureServer, OpenAfter: 2, OpenFor: time.Minute}); failErr != nil {
			t.Fatal(failErr.Display())
		}
	}

	next := func(tried ...string) state.Started {
		started, nextErr := store.Next(t.Context(), begin, tried)
		if nextErr != nil {
			t.Fatal(nextErr.Display())
		}

		return started
	}

	fail()

	if moved := next("a"); moved.Verdict != state.VerdictOK || moved.Candidate != 1 {
		t.Fatalf("failover = %+v", moved)
	}

	if none := next("a", "b"); none.Verdict != state.VerdictNone {
		t.Errorf("nothing left = %+v", none)
	}

	if back := mustStart(t, store, start("q2", nil)); back.Candidate != 0 {
		t.Errorf("one failure moved the session")
	}

	fail()

	if moved := mustStart(t, store, start("q3", nil)); moved.Candidate != 1 || moved.Skipped["a"] == "" {
		t.Errorf("an upstream that is out was used: %+v", moved)
	}

	client.Del(t.Context(), "aigw:open:a:m")

	if stays := mustStart(t, store, start("q4", nil)); stays.Candidate != 1 {
		t.Error("the session went back, and would lose its reasoning again")
	}

	if fresh := mustStart(t, store, start("q5", func(begin *state.Start) { begin.Session = "s2" })); fresh.Candidate != 0 {
		t.Error("a new session didn't start at the first upstream")
	}

	if preferred := mustStart(t, store, start("q6", func(begin *state.Start) { begin.Session = "s3"; begin.Origins = []string{"b", "a"} })); preferred.Candidate != 1 {
		t.Error("the upstream that can read the content wasn't preferred")
	}

	// One answer came from elsewhere, but the session lives at b.
	if home := mustStart(t, store, start("q7", func(begin *state.Start) { begin.Session = "s3"; begin.Origins = []string{"a", "b"} })); home.Candidate != 1 {
		t.Error("a single answer from elsewhere moved the session")
	}
}

// Taking a model out leaves a line for the worker, which stores the history.
func TestBreaksAreRemembered(t *testing.T) {
	store, clock, _ := newStore(t)

	failure := state.Failure{
		Upstream: "a", ModelID: "m", Model: "opus", Kind: state.FailureRateLimit, OpenAfter: 2, OpenFor: time.Minute,
		Status: 429, Message: "Too many requests.", RequestID: "request-2",
	}

	for range 2 {
		if failErr := store.Fail(t.Context(), failure); failErr != nil {
			t.Fatal(failErr.Display())
		}
	}

	breaks, readErr := store.Breaks(t.Context(), 10)
	if readErr != nil {
		t.Fatal(readErr.Display())
	}

	if len(breaks) != 1 {
		t.Fatalf("breaks = %+v, want one: the first failure takes nothing out", breaks)
	}

	opened := time.Unix(clock.Now().Unix(), 0).UTC()
	want := state.Break{
		ID: breaks[0].ID, Upstream: "a", ModelID: "m", Model: "opus", OpenedAt: opened, Until: opened.Add(time.Minute),
		Kind: state.FailureRateLimit, Failures: 2, Status: 429, Message: "Too many requests.", RequestID: "request-2",
	}
	if breaks[0] != want {
		t.Errorf("break = %+v, want %+v", breaks[0], want)
	}

	if forgetErr := store.ForgetBreaks(t.Context(), []string{breaks[0].ID}); forgetErr != nil {
		t.Fatal(forgetErr.Display())
	}

	if left, _ := store.Breaks(t.Context(), 10); len(left) != 0 {
		t.Errorf("a stored break is still there: %+v", left)
	}
}

// With everything out, trying one is better than refusing.
func TestAllOut(t *testing.T) {
	store, _, _ := newStore(t)

	for _, upstream := range []string{"a", "b"} {
		if failErr := store.Fail(t.Context(), state.Failure{Upstream: upstream, ModelID: "m", Kind: state.FailureServer, OpenAfter: 1, OpenFor: time.Minute}); failErr != nil {
			t.Fatal(failErr.Display())
		}
	}

	if started := mustStart(t, store, start("q1", nil)); started.Verdict != state.VerdictOK {
		t.Errorf("start = %+v", started)
	}
}

// With every upstream out after errors, the gateway still tries one, but
// not one whose quota is used up.
func TestAllOutRespectsQuota(t *testing.T) {
	store, _, _ := newStore(t)

	for _, name := range []string{"a", "b"} {
		if failErr := store.Fail(t.Context(), state.Failure{Upstream: name, ModelID: "m", Kind: state.FailureServer, OpenAfter: 1, OpenFor: time.Minute}); failErr != nil {
			t.Fatal(failErr.Display())
		}
	}

	begin := func(identifier string) state.Start {
		return start(identifier, func(begin *state.Start) {
			begin.Session = identifier
			begin.Candidates = []state.Candidate{{Upstream: "a", ModelID: "m", Pool: &state.Pool{Limit: 1000, Output: 700, NewUntil: 0.8, RunningUntil: 0.95}}, {Upstream: "b", ModelID: "m"}}
		})
	}

	first, firstErr := store.Start(t.Context(), begin("q1"))
	second, secondErr := store.Start(t.Context(), begin("q2"))

	if firstErr != nil || secondErr != nil || first.Candidate != 0 || second.Candidate != 1 || second.Verdict != state.VerdictOK {
		t.Errorf("first = %+v, second = %+v", first, second)
	}
}

func TestQuota(t *testing.T) {
	store, now, _ := newStore(t)

	pooled := func(session string, estimate int64) func(*state.Start) {
		return func(begin *state.Start) {
			begin.Session = session
			begin.Candidates[0].Pool = &state.Pool{Limit: 1000, Output: estimate, NewUntil: 0.8, RunningUntil: 0.95}
		}
	}
	upstream := func(id, session string, estimate int64) int {
		return mustStart(t, store, start(id, pooled(session, estimate))).Candidate
	}

	old := start("q1", pooled("old", 700))
	started := mustStart(t, store, old)

	for _, step := range []struct {
		id, session string
		estimate    int64
		want        int
		why         string
	}{
		{"q2", "new1", 150, 1, "85% is too full for a new session"},
		{"q3", "old", 200, 0, "90% is fine for a running one"},
		{"q4", "new2", 50, 1, "new sessions stay away until it is below 70%"},
		{"q5", "old", 100, 1, "over 95%, the running session moves"},
		{"q6", "old", 1, 1, "and stays there"},
	} {
		if got := upstream(step.id, step.session, step.estimate); got != step.want {
			t.Errorf("%s went to %d: %s", step.id, got, step.why)
		}
	}

	// The estimate was far too high.
	settle(t, store, old, started, 1, state.KindFinal, 10)

	if got := upstream("q7", "new3", 100); got != 0 {
		t.Error("the corrected count didn't make room")
	}

	now.Add(61 * time.Second)

	if got := upstream("q8", "new4", 799); got != 0 {
		t.Error("old tokens still count after a minute")
	}

	only := start("q9", pooled("new5", 500))
	only.Candidates = only.Candidates[:1]

	if full := mustStart(t, store, only); full.Verdict != state.VerdictFull || full.RetryAfter < 1 || full.RetryAfter > 60 {
		t.Errorf("no room anywhere = %+v", full)
	}

	now.Add(61 * time.Second)

	if failErr := store.Fail(t.Context(), state.Failure{Upstream: "a", ModelID: "m", Kind: state.FailureRateLimit, LowerQuota: true}); failErr != nil {
		t.Fatal(failErr.Display())
	}

	health, healthErr := store.Health(t.Context(), only.Candidates, now.Now())
	if healthErr != nil || health[0].Limit != 800 {
		t.Errorf("limit after a surprising 429 = %+v, %v", health, healthErr)
	}

	now.Add(60 * time.Second)

	if health, _ := store.Health(t.Context(), only.Candidates, now.Now()); health[0].Limit != 900 {
		t.Errorf("limit a minute later = %d, want 900", health[0].Limit)
	}
}

// Only the new part of a conversation uses Bedrock's quota.
func TestQuotaCountsNewInput(t *testing.T) {
	store, now, _ := newStore(t)

	turn := func(identifier string, input int64) int64 {
		begin := start(identifier, func(begin *state.Start) {
			begin.InputTokens = input
			begin.Candidates = []state.Candidate{{Upstream: "a", ModelID: "m", Pool: &state.Pool{Limit: 10000, NewUntil: 0.8, RunningUntil: 0.95}}}
		})
		mustStart(t, store, begin)

		health, healthErr := store.Health(t.Context(), begin.Candidates, now.Now())
		if healthErr != nil {
			t.Fatal(healthErr.Display())
		}

		return health[0].Used
	}

	if first, second := turn("q1", 1000), turn("q2", 1100); first != 1000 || second != 1100 {
		t.Errorf("used %d, then %d, want 1000 and 1100", first, second)
	}
}

// Many replicas at once never reserve more than the quota.
func TestQuotaRace(t *testing.T) {
	store, _, _ := newStore(t)

	var (
		group sync.WaitGroup
		mutex sync.Mutex
		taken int
	)

	// A hundred new connections at once take Docker on a Mac seconds.
	for index := range 40 {
		group.Go(func() {
			started, startErr := store.Start(t.Context(), start("q"+strconv.Itoa(index), func(begin *state.Start) {
				begin.Session = "s" + strconv.Itoa(index)
				begin.Candidates[0].Pool = &state.Pool{Limit: 1000, Output: 100, NewUntil: 0.8, RunningUntil: 0.95}
			}))
			if startErr != nil {
				t.Error(startErr.Display())

				return
			}

			mutex.Lock()
			defer mutex.Unlock()

			if started.Verdict == state.VerdictOK && started.Candidate == 0 {
				taken++
			}
		})
	}

	group.Wait()

	if taken != 8 {
		t.Errorf("%d requests of 100 tokens fit into 80%% of 1000", taken)
	}
}

func TestOrphansAndEvents(t *testing.T) {
	store, _, client := newStore(t)

	begin := start("q1", func(begin *state.Start) { begin.Budgets = []state.Budget{{Name: "session", Limit: 1000, Duration: 60}} })
	mustStart(t, store, begin)

	if _, nextErr := store.Next(t.Context(), begin, []string{"a"}); nextErr != nil {
		t.Fatal(nextErr.Display())
	}

	if orphans, _ := store.Orphans(t.Context()); len(orphans) != 0 {
		t.Fatal("a living replica has orphans")
	}

	client.Del(t.Context(), "aigw:lease:r1")

	orphans, orphansErr := store.Orphans(t.Context())
	if orphansErr != nil || len(orphans) != 1 || orphans[0].Event.Upstream != "b" || orphans[0].Event.Cost != 50 {
		t.Fatalf("orphans = %+v, %v", orphans, orphansErr)
	}

	if settleErr := store.Settle(t.Context(), orphans[0]); settleErr != nil {
		t.Fatal(settleErr.Display())
	}

	// The replica was only cut off and knows the real cost.
	settle(t, store, begin, state.Started{Candidate: 1}, 80, state.KindFinal, 0)

	if _, firstErr := store.Events(t.Context(), "w1", 10, time.Millisecond); firstErr != nil {
		t.Fatal(firstErr.Display())
	}

	events, eventsErr := store.Events(t.Context(), "w1", 10, 10*time.Millisecond)
	if eventsErr != nil || len(events) != 2 || events[0].Difference != 50 || events[1].Difference != 30 || events[1].Charges[0].Budget != "session" {
		t.Fatalf("events = %+v, %v", events, eventsErr)
	}

	if waiting, _, _ := store.Backlog(t.Context()); waiting != 2 {
		t.Errorf("backlog = %d", waiting)
	}

	if ackErr := store.Acknowledge(t.Context(), []string{events[0].ID, events[1].ID}); ackErr != nil {
		t.Fatal(ackErr.Display())
	}

	if waiting, _, _ := store.Backlog(t.Context()); waiting != 0 {
		t.Errorf("backlog after acknowledging = %d", waiting)
	}
}

func TestRestore(t *testing.T) {
	store, now, client := newStore(t)
	client.FlushDB(t.Context())

	if _, startErr := store.Start(t.Context(), start("q0", nil)); startErr != nil {
		t.Fatal(startErr.Display())
	}

	begun := now.Now().Unix() - 10
	budgets := []state.Budget{{Name: "session", Limit: 100, Duration: 60}}

	if rebuilding := mustStart(t, store, start("q1", nil)); rebuilding.Verdict != state.VerdictRebuilding {
		t.Fatalf("an empty Redis answered %s", rebuilding.Verdict)
	}

	restoreErr := store.Restore(t.Context(), state.Restored{
		Spends:  []state.Spend{{User: "u:1", Charge: state.Charge{Budget: "session", Start: begun, End: begun + 60}, Spent: 120, Granted: 30, Session: true}},
		Blocked: map[string]string{"u:2": "x"},
	})
	if restoreErr != nil {
		t.Fatal(restoreErr.Display())
	}

	states, _ := store.Budgets(t.Context(), "u:1", budgets, now.Now())
	if states[0].Spent != 120 || states[0].Limit != 130 || states[0].End != begun+60 {
		t.Errorf("restored budget = %+v", states)
	}
}

func TestSessions(t *testing.T) {
	store, _, _ := newStore(t)

	first, _ := store.SessionModel(t.Context(), "s1", "sonnet", "small")
	second, _ := store.SessionModel(t.Context(), "s1", "sonnet", "large")

	if first != "small" || second != "small" {
		t.Errorf("the model of the session = %s, then %s", first, second)
	}

	one, _ := store.Lock(t.Context(), "job", "w1", time.Minute)
	other, _ := store.Lock(t.Context(), "job", "w2", time.Minute)
	again, _ := store.Lock(t.Context(), "job", "w1", time.Minute)

	if !one || other || !again {
		t.Errorf("locks = %t %t %t", one, other, again)
	}
}

// A break ends with the first answer after the model came back, not with
// the timer. Until then, being taken out again is the same break.
func TestBreakEndsWithAnAnswer(t *testing.T) {
	store, clock, client := newStore(t)

	failure := state.Failure{Upstream: "a", ModelID: "m", Model: "opus", Kind: state.FailureServer, OpenAfter: 1, OpenFor: time.Minute, Status: 500}
	opened := time.Unix(clock.Now().Unix(), 0).UTC()

	fail := func() {
		t.Helper()

		if failErr := store.Fail(t.Context(), failure); failErr != nil {
			t.Fatal(failErr.Display())
		}
	}

	// expire stands in for the timer of the real Valkey, which the test's
	// clock doesn't move.
	expire := func() {
		t.Helper()

		if deleteErr := client.Del(t.Context(), "aigw:open:a:m").Err(); deleteErr != nil {
			t.Fatal(deleteErr)
		}
	}

	answer := func(identifier string) {
		t.Helper()

		begin := start(identifier, func(begin *state.Start) { begin.Candidates = []state.Candidate{{Upstream: "a", ModelID: "m"}} })
		settle(t, store, begin, mustStart(t, store, begin), 1, state.KindFinal, 0)
	}

	fail()
	answer("while-out")
	clock.Add(time.Minute)
	expire()
	fail()
	clock.Add(2 * time.Minute)
	expire()
	answer("back")
	answer("again")

	breaks, readErr := store.Breaks(t.Context(), 10)
	if readErr != nil {
		t.Fatal(readErr.Display())
	}

	for index := range breaks {
		breaks[index].ID = ""
	}

	want := []state.Break{
		{Upstream: "a", ModelID: "m", Model: "opus", OpenedAt: opened, Until: opened.Add(time.Minute), Kind: state.FailureServer, Failures: 1, Status: 500},
		{Upstream: "a", ModelID: "m", Model: "opus", OpenedAt: opened, Until: opened.Add(2 * time.Minute), Kind: state.FailureServer, Failures: 2, Status: 500},
		{Upstream: "a", ModelID: "m", OpenedAt: opened, ClosedAt: opened.Add(3 * time.Minute)},
	}

	if len(breaks) != len(want) {
		t.Fatalf("breaks = %+v, want %d entries: an answer while the model is out ends nothing, and only the first answer after it ends the break", breaks, len(want))
	}

	for index := range want {
		if breaks[index] != want[index] {
			t.Errorf("entry %d = %+v, want %+v", index, breaks[index], want[index])
		}
	}

	// The next break is a new one.
	fail()

	if breaks, _ = store.Breaks(t.Context(), 10); len(breaks) != 4 || !breaks[3].OpenedAt.Equal(opened.Add(3*time.Minute)) || breaks[3].Failures != 1 {
		t.Errorf("after the break ended, the next one = %+v, want a new start and a new count", breaks)
	}
}

func TestRefusalsAreCounted(t *testing.T) {
	store, clock, _ := newStore(t)

	minute := clock.Now().Truncate(time.Minute).Unix()
	first := []state.Refusal{{Minute: minute, Side: state.SideRule, Code: "budget_exhausted", Count: 2}, {Minute: minute - 60, Side: state.SideRequest, Code: "unknown_model", Count: 1}}

	for _, counts := range [][]state.Refusal{first, first, {{Minute: minute, Side: state.SideRule, Code: "budget_exhausted", Count: 5}}} {
		if countErr := store.Refused(t.Context(), "r1@1", counts); countErr != nil {
			t.Fatal(countErr.Display())
		}
	}

	if countErr := store.Refused(t.Context(), "r2@1", first[:1]); countErr != nil {
		t.Fatal(countErr.Display())
	}

	total := func() map[string]int64 {
		t.Helper()

		refusals, readErr := store.Refusals(t.Context())
		if readErr != nil {
			t.Fatal(readErr.Display())
		}

		sums := map[string]int64{}
		for _, refusal := range refusals {
			sums[strconv.FormatInt(refusal.Minute-minute, 10)+" "+string(refusal.Side)+" "+refusal.Code+" "+refusal.Source] = refusal.Count
		}

		return sums
	}

	sums := total()
	if len(sums) != 3 || sums["0 rule budget_exhausted r1@1"] != 5 || sums["0 rule budget_exhausted r2@1"] != 2 || sums["-60 request unknown_model r1@1"] != 1 {
		t.Errorf("refusals = %v: a source's count replaces its earlier one, and sources stay apart", sums)
	}

	if forgetErr := store.ForgetRefusals(t.Context(), time.Unix(minute, 0)); forgetErr != nil {
		t.Fatal(forgetErr.Display())
	}

	if sums = total(); len(sums) != 2 || sums["-60 request unknown_model r1@1"] != 0 {
		t.Errorf("after forgetting the minute before, refusals = %v", sums)
	}
}

// A request that runs while its budget changes still pays into the window
// it started in. Three things change under running requests: an admin
// edits the limit, the window ends, or the budget gets another window. None
// of them may lose the request's cost or move it elsewhere.
func TestBudgetChangesUnderARunningRequest(t *testing.T) {
	store, now, _ := newStore(t)

	begin := now.Now().Unix()
	weekly := state.Budget{Name: "weekly", Limit: 1000, Start: begin - 100, End: begin + 3600}
	with := func(budgets ...state.Budget) func(*state.Start) {
		return func(begin *state.Start) { begin.Budgets = budgets }
	}
	spent := func(budget state.Budget) cost.Micros {
		t.Helper()

		states, readErr := store.Budgets(t.Context(), "u:1", []state.Budget{budget}, now.Now())
		if readErr != nil {
			t.Fatal(readErr.Display())
		}

		return states[0].Spent
	}

	running := start("running", with(weekly))
	started := mustStart(t, store, running)

	// The limit goes down while the request runs. The next request sees
	// the new limit, and the running one is charged as it began.
	lowered := weekly
	lowered.Limit = 200

	settle(t, store, running, started, 250, state.KindFinal, 0)

	if got := spent(lowered); got != 250 {
		t.Errorf("after the limit changed, the window holds %d, want the 250 of the request that ran", got)
	}

	if next := mustStart(t, store, start("after", with(lowered))); next.Verdict != state.VerdictBudget {
		t.Errorf("start under the lowered limit = %+v, want the budget to be used up", next)
	}

	// The window ends while a request runs. Its cost belongs to the window
	// it started in, and the new window begins empty.
	late := start("late", with(weekly))
	lateStarted := mustStart(t, store, late)

	now.Add(2 * time.Hour)

	following := state.Budget{Name: "weekly", Limit: 1000, Start: weekly.End, End: weekly.End + 3600}

	settle(t, store, late, lateStarted, 40, state.KindFinal, 0)

	if got := spent(following); got != 0 {
		t.Errorf("the new window holds %d, want 0: the late request started in the old one", got)
	}

	// An admin gives the budget another window, such as a month in place
	// of a week. A window is counted from its start, so the new one begins
	// at zero and the old one keeps what it had.
	monthly := state.Budget{Name: "weekly", Limit: 1000, Start: following.Start - 86400, End: following.End + 86400}

	if got := spent(monthly); got != 0 {
		t.Errorf("the budget with a new window holds %d, want 0", got)
	}

	now.Add(-2 * time.Hour)

	if got := spent(weekly); got != 290 {
		t.Errorf("the old window holds %d, want the 250 and the 40 that were charged to it", got)
	}
}

// The gateway writes one key for every request it charged, to recognize a
// second settle of the same request. It is the largest thing in Redis under
// steady load, so it is small and short-lived, and these are the cases it
// exists for.
func TestSettlingTwice(t *testing.T) {
	const (
		id  = "019b76da-a800-79dd-84e4-61268c8034f5"
		key = "aigw:settled:" + id
	)

	session := state.Budget{Name: "session", Limit: 100_000, Duration: 60}
	with := func(begin *state.Start) { begin.Budgets = []state.Budget{session} }

	spent := func(t *testing.T, store *redis.Store, now *clock) cost.Micros {
		t.Helper()

		states, readErr := store.Budgets(t.Context(), "u:1", []state.Budget{session}, now.Now())
		if readErr != nil {
			t.Fatal(readErr.Display())
		}

		return states[0].Spent
	}

	events := func(t *testing.T, store *redis.Store) []int64 {
		t.Helper()

		_, _ = store.Events(t.Context(), "w1", 10, time.Millisecond)

		read, readErr := store.Events(t.Context(), "w1", 10, 10*time.Millisecond)
		if readErr != nil {
			t.Fatal(readErr.Display())
		}

		differences := make([]int64, 0, len(read))
		for _, event := range read {
			differences = append(differences, int64(event.Difference))
		}

		return differences
	}

	t.Run("the same settle again adds nothing", func(t *testing.T) {
		store, now, client := newStore(t)
		begin := start(id, with)
		started := mustStart(t, store, begin)

		// The replica never got the answer to its first settle.
		settle(t, store, begin, started, 300, state.KindFinal, 0)
		settle(t, store, begin, started, 300, state.KindFinal, 0)

		if got := spent(t, store, now); got != 300 {
			t.Errorf("spent = %d, want 300", got)
		}

		if got := events(t, store); !slices.Equal(got, []int64{300}) {
			t.Errorf("events = %v, want one", got)
		}

		// The key is the number and nothing else, for an hour.
		value, life := client.Get(t.Context(), key).Val(), client.TTL(t.Context(), key).Val()
		if value != "300" || life <= 59*time.Minute || life > time.Hour {
			t.Errorf("the key is %q for %v", value, life)
		}

		if size := client.MemoryUsage(t.Context(), key).Val(); size > 128 {
			t.Errorf("the key takes %d bytes", size)
		}
	})

	t.Run("a worker's estimate after the real cost is refused", func(t *testing.T) {
		store, now, _ := newStore(t)
		begin := start(id, with)
		started := mustStart(t, store, begin)

		// The worker read the open requests of a replica it took for dead,
		// and the replica settled before the worker did.
		settle(t, store, begin, started, 300, state.KindFinal, 0)
		settle(t, store, begin, started, 50, state.KindEstimated, 0)

		if got := spent(t, store, now); got != 300 {
			t.Errorf("spent = %d, want 300", got)
		}

		if got := events(t, store); !slices.Equal(got, []int64{300}) {
			t.Errorf("events = %v, want one", got)
		}
	})

	t.Run("a replica dies between its answer and the settle", func(t *testing.T) {
		store, now, client := newStore(t)
		begin := start(id, with)
		mustStart(t, store, begin)

		client.Del(t.Context(), "aigw:lease:r1")

		orphans, orphansErr := store.Orphans(t.Context())
		if orphansErr != nil || len(orphans) != 1 {
			t.Fatalf("orphans = %+v, %v", orphans, orphansErr)
		}

		// Two workers can find the same request.
		for range 2 {
			if settleErr := store.Settle(t.Context(), orphans[0]); settleErr != nil {
				t.Fatal(settleErr.Display())
			}
		}

		if got := spent(t, store, now); got != 50 {
			t.Errorf("spent = %d, want the estimate of 50 once", got)
		}

		if again, _ := store.Orphans(t.Context()); len(again) != 0 {
			t.Errorf("the request is still open: %+v", again)
		}

		// The person's slot is free again.
		if busy := client.Exists(t.Context(), "aigw:concurrent:u:1").Val(); busy != 0 {
			t.Error("the dead replica's request still counts as open")
		}

		// An estimate is remembered with its windows, for a day.
		value, life := client.Get(t.Context(), key).Val(), client.TTL(t.Context(), key).Val()
		if !strings.HasPrefix(value, "50\n[{") || life <= 23*time.Hour {
			t.Errorf("the key is %q for %v", value, life)
		}
	})

	t.Run("the replica was only cut off and reports the real cost much later", func(t *testing.T) {
		store, now, client := newStore(t)
		begin := start(id, with)
		mustStart(t, store, begin)

		client.Del(t.Context(), "aigw:lease:r1")

		orphans, _ := store.Orphans(t.Context())
		if len(orphans) != 1 {
			t.Fatalf("orphans = %+v", orphans)
		}

		if settleErr := store.Settle(t.Context(), orphans[0]); settleErr != nil {
			t.Fatal(settleErr.Display())
		}

		window := client.Keys(t.Context(), "aigw:spend:session:*").Val()

		// The request runs on for three hours, long after the person's
		// session window closed and beyond the life of an ordinary key.
		now.Add(3 * time.Hour)
		settle(t, store, begin, state.Started{}, 80, state.KindFinal, 0)

		if got := events(t, store); !slices.Equal(got, []int64{50, 30}) {
			t.Errorf("events = %v, want the estimate and the correction", got)
		}

		// The correction went to the window of the estimate.
		if len(window) != 1 || client.Get(t.Context(), window[0]).Val() != "80" {
			t.Errorf("the window %v holds %q, want 80", window, client.Get(t.Context(), window[0]).Val())
		}

		// From here on only a repeat can come, so the key is short again.
		if value, life := client.Get(t.Context(), key).Val(), client.TTL(t.Context(), key).Val(); value != "80" || life > time.Hour {
			t.Errorf("the key is %q for %v", value, life)
		}

		settle(t, store, begin, state.Started{}, 80, state.KindFinal, 0)

		if got := events(t, store); len(got) != 0 {
			t.Errorf("a repeat made the events %v", got)
		}
	})

	t.Run("a repeat after the key is gone is charged again", func(t *testing.T) {
		store, now, client := newStore(t)
		begin := start(id, with)
		started := mustStart(t, store, begin)

		settle(t, store, begin, started, 300, state.KindFinal, 0)

		// What the gateway gives up for the short life: a replica that was
		// cut off from Redis for longer than the key lives, with a settle
		// whose answer it never got.
		if gone := client.Del(t.Context(), key).Val(); gone != 1 {
			t.Fatal("there was no key")
		}

		settle(t, store, begin, started, 300, state.KindFinal, 0)

		if got := spent(t, store, now); got != 600 {
			t.Errorf("spent = %d, want the request twice", got)
		}
	})
}

// An amount keeps all its digits on the way through the scripts, also one
// that nobody meant: a limit with three zeros too many must not stop the
// gateway from reading Redis's answer.
func TestLargeAmounts(t *testing.T) {
	const huge = cost.Micros(1_000_000_000_000_007) // a little over 10^15

	cases := []struct {
		name  string
		limit cost.Micros
		spend cost.Micros
		grant cost.Micros
	}{
		{name: "a limit of 10^15", limit: huge, spend: 300},
		{name: "a spend of 10^15", limit: 2 * huge, spend: huge},
		{name: "a grant of 10^15", limit: 1000, spend: 300, grant: huge},
		{name: "fourteen digits, the most that was ever right", limit: 99_999_999_999_999, spend: 99_999_999_999_998},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, now, _ := newStore(t)

			weekly := state.Budget{Name: "weekly", Limit: tc.limit, Start: now.Now().Unix() - 100, End: now.Now().Unix() + 86400}
			session := state.Budget{Name: "session", Limit: tc.limit, Duration: 3600}
			with := func(begin *state.Start) { begin.Budgets = []state.Budget{weekly, session}; begin.Estimate = huge }

			first := start("q1", with)
			started := mustStart(t, store, first)

			if started.Verdict != state.VerdictOK || started.Budgets[0].Limit != tc.limit {
				t.Fatalf("start = %+v", started)
			}

			if tc.grant != 0 {
				if _, grantErr := store.Grant(t.Context(), "u:1", session, int64(tc.grant), now.Now()); grantErr != nil {
					t.Fatal(grantErr.Display())
				}
			}

			// A move to the other upstream writes the record of the
			// running request a second time.
			if _, nextErr := store.Next(t.Context(), first, []string{"a"}); nextErr != nil {
				t.Fatal(nextErr.Display())
			}

			settle(t, store, first, state.Started{Candidate: 1}, tc.spend, state.KindFinal, 0)

			second := mustStart(t, store, start("q2", with))
			if second.Verdict != state.VerdictOK || second.Budgets[0].Spent != tc.spend || second.Budgets[1].Spent != tc.spend || second.Budgets[1].Limit != tc.limit+tc.grant {
				t.Fatalf("second start = %+v", second)
			}

			states, readErr := store.Budgets(t.Context(), "u:1", []state.Budget{weekly, session}, now.Now())
			if readErr != nil || states[1].Spent != tc.spend || states[1].Granted != tc.grant {
				t.Fatalf("budgets = %+v, %v", states, readErr)
			}

			_, _ = store.Events(t.Context(), "w1", 10, time.Millisecond)

			events, eventsErr := store.Events(t.Context(), "w1", 10, 10*time.Millisecond)
			if eventsErr != nil || len(events) != 1 || events[0].Difference != tc.spend || events[0].Event.Cost != tc.spend {
				t.Fatalf("events = %+v, %v", events, eventsErr)
			}
		})
	}
}
