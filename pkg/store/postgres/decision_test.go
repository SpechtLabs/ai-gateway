package postgres_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// TestDecision stores events with and without a trace and reads them back
// by request ID. An estimate knows no trace, the real event that corrects
// it brings one, and a later correction without one keeps it.
func TestDecision(t *testing.T) {
	database := postgrestest.New(t)

	trace := &state.Trace{
		Renamed:    state.Reason{Code: state.ReasonAlias, Name: "claude-opus-5-5"},
		Allowed:    state.Reason{Code: state.ReasonGrantRule, Name: "everyday", Detail: "access/main.sigil:9 (engineering)"},
		Candidates: []state.TraceCandidate{{Upstream: "bedrock", ModelID: "x", Outcome: state.OutcomeCalled, Reason: state.Reason{Code: state.ReasonFirst}}},
		Calls:      []state.TraceCall{{Upstream: "bedrock", ModelID: "x", Endpoint: "runtime", Format: "messages", Status: 200, FirstByteMillis: 300, DurationMillis: 900, RequestID: "req_1"}},
		Changes:    []state.Reason{{Code: state.ReasonCachePoints}},
		Budgets:    []state.TraceBudget{{Name: "weekly", Reserved: 50, Settled: 40}},
	}

	// The gateway's own IDs are of version 7, whose time narrows the search.
	made, makeErr := uuid.NewV7()
	if makeErr != nil {
		t.Fatal(makeErr)
	}

	own := made.String()

	ingest(t, database,
		charged(1, own, state.KindFinal, 40, 40, func(event *state.Event) {
			event.Trace = trace
			event.Tried = []state.Attempt{{Upstream: "bedrock", Status: 200, Millis: 300}}
		}),
		charged(2, "untraced", state.KindEstimated, 10, 10),
		charged(3, "corrected", state.KindEstimated, 10, 10),
	)
	ingest(t, database, charged(4, "corrected", state.KindFinal, 12, 2, func(event *state.Event) { event.Trace = trace }))
	ingest(t, database, charged(5, "corrected", state.KindFinal, 13, 1))

	cases := []struct {
		name, id  string
		wantTrace bool
		wantGone  bool
	}{
		{name: "an event with a trace", id: own, wantTrace: true},
		{name: "an estimate has none", id: named("untraced")},
		{name: "a correction brings one, and a later one keeps it", id: named("corrected"), wantTrace: true},
		{name: "an unknown request", id: uuid.NewString(), wantGone: true},
		{name: "something that is no ID", id: "'; DROP TABLE usage_events; --", wantGone: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			found, readErr := database.Decision(t.Context(), tc.id)

			if _, gone := errors.AsType[*store.NotFoundError](readErr); gone != tc.wantGone {
				t.Fatalf("Decision() error = %v, want not found: %v", readErr, tc.wantGone)
			}

			if tc.wantGone {
				return
			}

			if readErr != nil {
				t.Fatal(readErr.Display())
			}

			if found.User != "entra:11" || found.RequestedModel != "opus" || found.Model != "claude-opus-5-5" {
				t.Errorf("found = %+v", found)
			}

			// What the event says about its last call is always there, for
			// events that list no calls.
			if found.Last.Upstream == "" || found.Last.Status == 0 {
				t.Errorf("the last call = %+v, calls = %d, want the upstream and the status of the event", found.Last, found.Calls)
			}

			if (found.Trace != nil) != tc.wantTrace || (tc.wantTrace && !reflect.DeepEqual(found.Trace, trace)) {
				t.Errorf("trace = %+v, want %+v (%v)", found.Trace, trace, tc.wantTrace)
			}
		})
	}
}
