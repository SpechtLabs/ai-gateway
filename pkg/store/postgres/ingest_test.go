package postgres_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// noon is the time of most tests.
var noon = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

// week is the window the test events are charged to.
var week = state.Charge{Budget: "weekly", Start: noon.Add(-60 * time.Hour).Unix(), End: noon.Add(108 * time.Hour).Unix()}

// charged returns an event as Redis delivers it.
func charged(stream int, request string, kind state.Kind, micros, difference cost.Micros, changes ...func(*state.Event)) state.Charged {
	event := state.Event{
		RequestID: request, StartedAt: noon, User: "entra:11", UserName: "Eva Example", Groups: []string{"engineering"},
		Client: "claude", Session: "s-one", Endpoint: "/v1/messages", RequestedModel: "opus", Model: "claude-opus-5-5",
		Upstream: "bedrock", ModelID: "x", Retention: "none", Status: 200, Attempts: 1, DurationMillis: 1000,
		Usage: cost.Usage{Input: 10, Output: 5}, Cost: micros, Kind: kind,
	}
	for _, change := range changes {
		change(&event)
	}

	return state.Charged{ID: fmt.Sprintf("%d-0", stream), Difference: difference, Charges: []state.Charge{week}, Event: event}
}

// named returns the ID Postgres keeps for a request that a test names in
// plain words.
func named(name string) string {
	return postgres.StoredID(name, noon)
}

// grantID returns the ID of the nth grant of a test.
func grantID(number int) string {
	return fmt.Sprintf("019b76da-a800-7000-8000-%012d", number)
}

func ingest(t *testing.T, database *postgres.Database, events ...state.Charged) {
	t.Helper()

	if ingestErr := database.Ingest(t.Context(), events); ingestErr != nil {
		t.Fatal(ingestErr.Display())
	}
}

// books is every place an amount ends up in.
type books struct {
	events, hours, session, budget, day int64
	requests                            int64
}

// read adds up the events, the hourly totals, the sessions, the budget and
// the daily total. They have to agree.
func read(t *testing.T, database *postgres.Database) books {
	t.Helper()

	var found books

	events, eventErr := database.Events(t.Context(), store.EventFilter{Limit: 10_000})
	if eventErr != nil {
		t.Fatal(eventErr.Display())
	}

	duration, firstByte := int64(0), int64(0)

	for _, event := range events {
		found.events += event.CostMicros
		found.requests++
		duration += event.DurationMillis
		firstByte += event.FirstByteMillis
	}

	// The hourly totals and the events must agree on the time spent, and
	// grouping by hour must not lose a request.
	for _, dimension := range []store.Dimension{store.DimensionUpstream, store.DimensionHour} {
		rows, rowErr := database.Summary(t.Context(), store.SummaryFilter{GroupBy: []store.Dimension{dimension}})
		if rowErr != nil {
			t.Fatal(rowErr.Display())
		}

		sum := v1alpha1.UsageSummaryRow{}
		for _, row := range rows {
			sum.Requests += row.Requests
			sum.DurationMillis += row.DurationMillis
			sum.FirstByteMillis += row.FirstByteMillis
		}

		if sum.Requests != found.requests || sum.DurationMillis != duration || sum.FirstByteMillis != firstByte {
			t.Errorf("by %s: %d requests, %d ms, %d ms to the first byte; the events have %d, %d, %d",
				dimension, sum.Requests, sum.DurationMillis, sum.FirstByteMillis, found.requests, duration, firstByte)
		}
	}

	hours, hourErr := database.Summary(t.Context(), store.SummaryFilter{GroupBy: []store.Dimension{store.DimensionUpstream}})
	if hourErr != nil {
		t.Fatal(hourErr.Display())
	}

	requests := int64(0)
	for _, row := range hours {
		found.hours += row.CostMicros
		requests += row.Requests
	}

	if requests != found.requests {
		t.Errorf("the hourly totals count %d requests, there are %d events", requests, found.requests)
	}

	sessions, sessionErr := database.Sessions(t.Context(), store.SessionFilter{})
	if sessionErr != nil {
		t.Fatal(sessionErr.Display())
	}

	for _, session := range sessions.Items {
		found.session += session.CostMicros
	}

	// The total of the list is the sum of its sessions.
	if total := sessions.Total; total == nil || total.CostMicros != found.session || total.Sessions != int64(len(sessions.Items)) || total.Requests != found.requests {
		t.Errorf("the total of the sessions is %+v, the sessions cost %d in %d requests", total, found.session, found.requests)
	}

	restored, restoreErr := database.Restore(t.Context(), noon, nil)
	if restoreErr != nil {
		t.Fatal(restoreErr.Display())
	}

	for _, spend := range restored.Spends {
		found.budget += int64(spend.Spent)
	}

	for _, total := range restored.Totals {
		found.day += int64(total)
	}

	return found
}

func same(requests, micros int64) books {
	return books{events: micros, hours: micros, session: micros, budget: micros, day: micros, requests: requests}
}

func TestIngest(t *testing.T) {
	t.Parallel()

	foundry := func(event *state.Event) { event.Upstream, event.Status = "foundry", 500 }
	noGroups := func(event *state.Event) { event.Groups = nil }
	estimate := charged(1, "a", state.KindEstimated, 50, 50)
	real := charged(2, "a", state.KindFinal, 80, 30)

	cases := []struct {
		name    string
		batches [][]state.Charged
		want    books
	}{
		{name: "one", batches: [][]state.Charged{{real}}, want: books{events: 80, hours: 80, session: 80, budget: 30, day: 80, requests: 1}},
		{name: "delivered twice", batches: [][]state.Charged{{estimate}, {estimate}}, want: same(1, 50)},
		{name: "twice in one batch", batches: [][]state.Charged{{estimate, estimate}}, want: same(1, 50)},
		{name: "corrected", batches: [][]state.Charged{{estimate}, {real}}, want: same(1, 80)},
		{name: "corrected in one batch", batches: [][]state.Charged{{estimate, real}}, want: same(1, 80)},
		{name: "corrected, then delivered again", batches: [][]state.Charged{{estimate}, {real}, {estimate, real}}, want: same(1, 80)},
		{name: "estimate arrives late", batches: [][]state.Charged{{real}, {estimate}}, want: same(1, 80)},
		{
			name: "estimate written after the real cost",
			// Redis doesn't do this. If it happened, the budget would follow Redis.
			batches: [][]state.Charged{{charged(1, "a", state.KindFinal, 80, 80)}, {charged(2, "a", state.KindEstimated, 50, 0)}},
			want:    same(1, 80),
		},
		{
			name:    "cheaper correction at another upstream",
			batches: [][]state.Charged{{charged(1, "a", state.KindPartial, 90, 90)}, {charged(2, "a", state.KindFinal, 40, -50, foundry)}},
			want:    same(1, 40),
		},
		{
			name:    "two corrections out of order",
			batches: [][]state.Charged{{charged(9, "a", state.KindFinal, 40, -50)}, {charged(3, "a", state.KindPartial, 90, 90)}},
			want:    same(1, 40),
		},
		{
			name:    "correction without groups",
			batches: [][]state.Charged{{charged(1, "a", state.KindPartial, 10, 10, noGroups)}, {charged(2, "a", state.KindFinal, 30, 20, noGroups)}},
			want:    same(1, 30),
		},
		{
			name:    "three requests",
			batches: [][]state.Charged{{estimate, charged(4, "b", state.KindFinal, 5, 5)}, {real, charged(5, "c", state.KindFinal, 7, 7)}},
			want:    same(3, 92),
		},
		{
			name: "texts Postgres can't store",
			batches: [][]state.Charged{{charged(1, "a", state.KindFinal, 80, 80, func(event *state.Event) {
				event.Client, event.RequestedModel, event.Groups = "a\x00b\xff", string(make([]byte, 10_000)), []string{"\x00"}
			})}},
			want: same(1, 80),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			database := postgrestest.New(t, postgres.WithSessionBudgets([]string{"session"}))
			for _, batch := range tc.batches {
				ingest(t, database, batch...)
			}

			if got := read(t, database); got != tc.want {
				t.Errorf("books = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// Several workers deliver the same events in different orders and batches,
// with an estimate and two corrections for every request.
func TestIngestConcurrent(t *testing.T) {
	t.Parallel()

	const requests, workers = 60, 8

	database := postgrestest.New(t)

	events, want := make([]state.Charged, 0, 3*requests), int64(0)

	for index := range requests {
		request := fmt.Sprintf("r%d", index)
		user := func(event *state.Event) {
			event.User = fmt.Sprintf("entra:%d", index%5)
			event.Session = fmt.Sprintf("s%d", index%7)
			event.StartedAt = noon.Add(time.Duration(index) * 25 * time.Minute)
		}
		events = append(events,
			charged(index*10+1, request, state.KindEstimated, 100, 100, user),
			charged(index*10+2, request, state.KindPartial, 70, -30, user),
			charged(index*10+3, request, state.KindFinal, cost.Micros(200+index), cost.Micros(130+index), user))
		want += int64(200 + index)
	}

	var running sync.WaitGroup

	for worker := range workers {
		running.Go(func() {
			random := rand.New(rand.NewPCG(uint64(worker), 1))
			mine := slices.Clone(events)
			random.Shuffle(len(mine), func(left, right int) { mine[left], mine[right] = mine[right], mine[left] })

			for batch := range slices.Chunk(mine, 1+random.IntN(40)) {
				if ingestErr := database.Ingest(t.Context(), batch); ingestErr != nil {
					t.Error(ingestErr.Display())
				}
			}
		})
	}

	running.Wait()

	if got := read(t, database); got != same(requests, want) {
		t.Errorf("books = %+v, want %+v", got, same(requests, want))
	}

	// The users and sessions saw every request once.
	detail, sessionErr := database.Session(t.Context(), "entra:0", "s0")
	if sessionErr != nil {
		t.Fatal(sessionErr.Display())
	}

	if detail.Requests != int64(len(detail.Events)) || detail.Requests == 0 {
		t.Errorf("the session counts %d requests and has %d", detail.Requests, len(detail.Events))
	}
}

func TestIngestAllOrNothing(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t)
	damaged := charged(2, "b", state.KindFinal, 5, 5)
	damaged.ID = "not-an-id"

	if ingestErr := database.Ingest(t.Context(), []state.Charged{charged(1, "a", state.KindFinal, 80, 80), damaged}); ingestErr == nil {
		t.Fatal("the damaged event was accepted")
	}

	if got := read(t, database); got != (books{}) {
		t.Errorf("a part was stored: %+v", got)
	}
}

func TestIngestKeepsDetails(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t)
	ingest(t, database,
		charged(1, "a", state.KindFinal, 80, 80, func(event *state.Event) {
			event.Findings = []state.Finding{{Decision: "flag", Reason: "secret", Rule: "x.sigil:5", Detector: "aws"}}
			event.Agent, event.AgentName, event.AgentParent = "sub", "/root/tests/unit", "above"
		}),
		charged(2, "b", state.KindFinal, 80, 80, func(event *state.Event) {
			event.StartedAt = noon.Add(time.Minute)
			event.UserName, event.Groups, event.Model = "Eva New", []string{"b", "a", "b"}, "claude-haiku-5-5"
		}))

	detail, sessionErr := database.Session(t.Context(), "", "s-one")
	if sessionErr != nil {
		t.Fatal(sessionErr.Display())
	}

	if want := (v1alpha1.Finding{Decision: "flag", Reason: "secret", Rule: "x.sigil:5", Detector: "aws"}); len(detail.Events) != 2 ||
		!slices.Equal(detail.Events[0].Findings, []v1alpha1.Finding{want}) || detail.Events[0].Agent != "sub" ||
		detail.Events[0].AgentName != "/root/tests/unit" || detail.Events[0].AgentParent != "above" || detail.Events[1].AgentName != "" {
		t.Errorf("events = %+v", detail.Events)
	}

	if !slices.Equal(detail.Models, []string{"claude-haiku-5-5", "claude-opus-5-5"}) || !detail.EndedAt.Equal(noon.Add(61*time.Second)) {
		t.Errorf("session = %+v", detail.Session)
	}

	user, userErr := database.User(t.Context(), "entra:11", noon)
	if userErr != nil {
		t.Fatal(userErr.Display())
	}

	if user.Name != "Eva New" || !slices.Equal(user.Groups, []string{"a", "b"}) || !user.FirstSeen.Equal(noon) || !user.LastSeen.Equal(noon.Add(time.Minute)) {
		t.Errorf("user = %+v", user)
	}
}
