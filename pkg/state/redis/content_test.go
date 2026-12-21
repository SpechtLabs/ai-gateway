package redis_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// TestContents hands content to the workers and takes it away again.
func TestContents(t *testing.T) {
	store, _, _ := newStore(t)

	content := func(id string) state.Content {
		return state.Content{
			RequestID: id, StartedAt: time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC), User: "entra:eva",
			Sent:   state.Body{Format: "messages", Text: `{"text":"zwölf \u0000 Bäume"}`, Headers: map[string][]string{"User-Agent": {"a-program/1.0"}}},
			Answer: &state.Body{Format: "messages", Text: strings.Repeat("a", 300_000), Truncated: true, Bytes: 900_000},
		}
	}

	for _, id := range []string{"one", "two", "three"} {
		if keepErr := store.Keep(t.Context(), content(id)); keepErr != nil {
			t.Fatalf("Keep(%s) = %v", id, keepErr)
		}
	}

	first, firstErr := store.Waiting(t.Context(), 2)
	if firstErr != nil || len(first) != 2 || !reflect.DeepEqual(first[0].Content, content("one")) || first[1].Content.RequestID != "two" {
		t.Fatalf("Waiting(2) = %d entries, %v, want the two oldest as they were kept", len(first), firstErr)
	}

	// Reading takes nothing away: a worker that dies leaves it to the next.
	if again, _ := store.Waiting(t.Context(), 2); len(again) != 2 || again[0].ID != first[0].ID {
		t.Errorf("Waiting(2) again = %d entries, want the same two", len(again))
	}

	if forgetErr := store.Forget(t.Context(), []string{first[0].ID, first[1].ID}); forgetErr != nil {
		t.Fatalf("Forget() = %v", forgetErr)
	}

	if forgetErr := store.Forget(t.Context(), nil); forgetErr != nil {
		t.Errorf("Forget() of nothing = %v", forgetErr)
	}

	rest, restErr := store.Waiting(t.Context(), 10)
	if restErr != nil || len(rest) != 1 || rest[0].Content.RequestID != "three" {
		t.Errorf("Waiting() after Forget = %+v, %v, want only the third", len(rest), restErr)
	}
}

// TestContentsAreBounded proves that content nobody takes can't fill Redis.
func TestContentsAreBounded(t *testing.T) {
	store, _, _ := newStore(t)

	// Redis trims in whole nodes of a hundred entries, so the bound is
	// near a thousand, and never far above.
	for range 1500 {
		if keepErr := store.Keep(t.Context(), state.Content{RequestID: "r"}); keepErr != nil {
			t.Fatalf("Keep() = %v", keepErr)
		}
	}

	waiting, waitingErr := store.Waiting(t.Context(), 5000)
	if waitingErr != nil || len(waiting) < 1000 || len(waiting) > 1200 {
		t.Errorf("%d contents wait, %v, want about a thousand", len(waiting), waitingErr)
	}
}
