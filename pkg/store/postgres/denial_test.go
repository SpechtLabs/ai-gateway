package postgres_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// TestDenials stores why requests were refused, reads one back by its
// request ID and deletes the old ones.
func TestDenials(t *testing.T) {
	database := postgrestest.New(t)

	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	old, recent := uuid.Must(uuid.NewV7()).String(), uuid.Must(uuid.NewV7()).String()

	denial := func(id string, at time.Time, model string) state.Denial {
		return state.Denial{
			RequestID: id, At: at, User: "entra:eva", Endpoint: "/v1/messages", RequestedModel: model, Model: "fable", Status: 403, Error: "model_not_allowed",
			Trace: state.Trace{
				Refused:    state.Reason{Code: state.ReasonRefusedAccess, Name: "fable"},
				Candidates: []state.TraceCandidate{{Upstream: "bedrock", Outcome: state.OutcomeSkipped, Reason: state.Reason{Code: state.ReasonRetention}}},
			},
		}
	}

	// A zero byte in the name of a model is what a client can send and
	// jsonb can't keep.
	sent := []state.Denial{denial(old, now.Add(-40*24*time.Hour), "best"), denial(recent, now.Add(-time.Hour), "be\x00st")}
	if saveErr := database.SaveDenials(t.Context(), sent); saveErr != nil {
		t.Fatalf("SaveDenials() = %v", saveErr)
	}

	// Two workers store the same one.
	if saveErr := database.SaveDenials(t.Context(), sent[:1]); saveErr != nil {
		t.Fatalf("SaveDenials() again = %v", saveErr)
	}

	found, readErr := database.Denial(t.Context(), old)
	if readErr != nil || !reflect.DeepEqual(found, sent[0]) {
		t.Errorf("Denial() = %+v, %v, want %+v", found, readErr, sent[0])
	}

	if found, readErr = database.Denial(t.Context(), recent); readErr != nil || found.RequestedModel != "best" {
		t.Errorf("Denial() of the odd name = %+v, %v, want it without the zero byte", found, readErr)
	}

	var notFound *store.NotFoundError

	for name, id := range map[string]string{"an unknown request": uuid.NewString(), "an ID that is none": "nothing"} {
		if _, missErr := database.Denial(t.Context(), id); !errors.As(missErr, &notFound) {
			t.Errorf("Denial() of %s = %v, want NotFoundError", name, missErr)
		}
	}

	if expireErr := database.ExpireDenials(t.Context(), now.Add(-30*24*time.Hour)); expireErr != nil {
		t.Fatalf("ExpireDenials() = %v", expireErr)
	}

	if _, goneErr := database.Denial(t.Context(), old); !errors.As(goneErr, &notFound) {
		t.Errorf("Denial() of the old one = %v, want NotFoundError", goneErr)
	}

	if _, keptErr := database.Denial(t.Context(), recent); keptErr != nil {
		t.Errorf("Denial() of the recent one = %v, want it kept", keptErr)
	}
}

// TestDenialsAreListed pages through the refusals of a person and of
// everybody, and adds up what was only counted.
func TestDenialsAreListed(t *testing.T) {
	database := postgrestest.New(t)

	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	denials := make([]state.Denial, 0, 61)

	for index := range 60 {
		denials = append(denials, state.Denial{
			RequestID: uuid.Must(uuid.NewV7()).String(), At: now.Add(-time.Duration(index) * time.Minute), User: "entra:eva", RequestedModel: "best", Status: 429, Error: "budget_exhausted",
			Trace: state.Trace{Refused: state.Reason{Code: state.ReasonRefusedBudget, Name: "weekly"}},
		})
	}

	denials = append(denials, state.Denial{RequestID: uuid.Must(uuid.NewV7()).String(), At: now.Add(-30 * time.Second), User: "entra:sam", Status: 403, Error: "model_not_allowed", More: 3})

	if saveErr := database.SaveDenials(t.Context(), denials); saveErr != nil {
		t.Fatalf("SaveDenials() = %v", saveErr)
	}

	// The replica hands the newest of eva over again, with its count, and a
	// second worker stores an older copy without one after that.
	counted := denials[0]
	counted.More = 40

	for _, again := range []state.Denial{counted, denials[0]} {
		if saveErr := database.SaveDenials(t.Context(), []state.Denial{again}); saveErr != nil {
			t.Fatalf("SaveDenials() again = %v", saveErr)
		}
	}

	if found, readErr := database.Denial(t.Context(), counted.RequestID); readErr != nil || found.More != 40 {
		t.Errorf("Denial() = %+v, %v, want 40 more", found, readErr)
	}

	cases := []struct {
		name      string
		filter    store.DenialFilter
		wantPages []int
		wantMore  int64
		wantFirst string
	}{
		{name: "one person's, in two pages", filter: store.DenialFilter{User: "entra:eva"}, wantPages: []int{50, 10}, wantMore: 40, wantFirst: denials[0].RequestID},
		{name: "everybody's", filter: store.DenialFilter{}, wantPages: []int{50, 11}, wantMore: 43, wantFirst: denials[0].RequestID},
		{name: "a time range, whose end is not included", filter: store.DenialFilter{User: "entra:eva", From: now.Add(-5 * time.Minute), To: now}, wantPages: []int{5}, wantFirst: denials[1].RequestID},
		{name: "somebody who was never refused", filter: store.DenialFilter{User: "entra:nobody"}, wantPages: []int{0}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			filter := tc.filter
			seen := map[string]bool{}

			for number, want := range tc.wantPages {
				page, listErr := database.Denials(t.Context(), filter)
				if listErr != nil {
					t.Fatalf("Denials() = %v", listErr)
				}

				if len(page.Items) != want || page.More != tc.wantMore || (page.NextPage != "") != (number < len(tc.wantPages)-1) {
					t.Fatalf("page %d has %d items, %d more and the next page %q, want %d items and %d more", number, len(page.Items), page.More, page.NextPage, want, tc.wantMore)
				}

				if number == 0 && want > 0 && page.Items[0].RequestID != tc.wantFirst {
					t.Errorf("the first is %s, want the newest, %s", page.Items[0].RequestID, tc.wantFirst)
				}

				for index, item := range page.Items {
					if seen[item.RequestID] || (index > 0 && item.At.After(page.Items[index-1].At)) || item.Trace.Refused.Code == "" && item.User == "entra:eva" {
						t.Fatalf("item %d of page %d = %+v: twice, out of order or without its reason", index, number, item)
					}

					seen[item.RequestID] = true
				}

				filter.Page = page.NextPage
			}
		})
	}

	var invalid *store.InvalidError
	if _, pageErr := database.Denials(t.Context(), store.DenialFilter{Page: "nothing"}); !errors.As(pageErr, &invalid) {
		t.Errorf("Denials() with a page that is none = %v, want InvalidError", pageErr)
	}
}
