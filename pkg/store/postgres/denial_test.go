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
