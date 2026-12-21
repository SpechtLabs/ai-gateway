package redis_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// TestDenials hands refusals to the workers and takes them away again.
func TestDenials(t *testing.T) {
	store, _, _ := newStore(t)

	denial := func(id string) state.Denial {
		return state.Denial{
			RequestID: id, At: time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC), User: "entra:eva", Endpoint: "/v1/messages",
			RequestedModel: "best", Model: "fable", Status: 429, Error: "budget_exhausted",
			Trace: state.Trace{
				Renamed: state.Reason{Code: state.ReasonAlias, Name: "fable"},
				Refused: state.Reason{Code: state.ReasonRefusedBudget, Name: "weekly", Used: 40_000_000, Limit: 40_000_000},
			},
		}
	}

	for _, id := range []string{"one", "two", "three"} {
		if keepErr := store.KeepDenial(t.Context(), denial(id)); keepErr != nil {
			t.Fatalf("KeepDenial(%s) = %v", id, keepErr)
		}
	}

	first, firstErr := store.WaitingDenials(t.Context(), 2)
	if firstErr != nil || len(first) != 2 || !reflect.DeepEqual(first[0].Denial, denial("one")) || first[1].Denial.RequestID != "two" {
		t.Fatalf("WaitingDenials(2) = %+v, %v, want the two oldest as they were kept", first, firstErr)
	}

	if forgetErr := store.ForgetDenials(t.Context(), []string{first[0].ID, first[1].ID}); forgetErr != nil {
		t.Fatalf("ForgetDenials() = %v", forgetErr)
	}

	if forgetErr := store.ForgetDenials(t.Context(), nil); forgetErr != nil {
		t.Errorf("ForgetDenials() of nothing = %v", forgetErr)
	}

	rest, restErr := store.WaitingDenials(t.Context(), 10)
	if restErr != nil || len(rest) != 1 || rest[0].Denial.RequestID != "three" {
		t.Errorf("WaitingDenials() after ForgetDenials = %+v, %v, want only the third", rest, restErr)
	}
}
