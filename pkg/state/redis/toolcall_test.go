package redis_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// TestCalls hands records of tool calls to the workers and takes them away
// again.
func TestCalls(t *testing.T) {
	store, _, _ := newStore(t)

	call := func(id string) state.ToolCall {
		return state.ToolCall{
			ID: id, At: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC), User: "entra:eva", Client: "claude-code", ClientVersion: "2.1.0",
			Session: "s-1", Revision: "2025-11-25", Server: "tracker", Tool: "merge", Decision: state.CallDenied, Reason: "main_is_protected", Rule: "tool/main.sigil:6",
			Secrets: []string{"github-token"}, Status: 200, DurationMillis: 12, ArgumentBytes: 300,
		}
	}

	for _, id := range []string{"one", "two", "three"} {
		if keepErr := store.KeepCall(t.Context(), call(id)); keepErr != nil {
			t.Fatalf("KeepCall(%s) = %v", id, keepErr)
		}
	}

	first, firstErr := store.WaitingCalls(t.Context(), 2)
	if firstErr != nil || len(first) != 2 || !reflect.DeepEqual(first[0].Call, call("one")) || first[1].Call.ID != "two" {
		t.Fatalf("WaitingCalls(2) = %+v, %v, want the two oldest as they were kept", first, firstErr)
	}

	if forgetErr := store.ForgetCalls(t.Context(), []string{first[0].ID, first[1].ID}); forgetErr != nil {
		t.Fatalf("ForgetCalls() = %v", forgetErr)
	}

	if forgetErr := store.ForgetCalls(t.Context(), nil); forgetErr != nil {
		t.Errorf("ForgetCalls() of nothing = %v", forgetErr)
	}

	rest, restErr := store.WaitingCalls(t.Context(), 10)
	if restErr != nil || len(rest) != 1 || rest[0].Call.ID != "three" {
		t.Errorf("WaitingCalls() after ForgetCalls = %+v, %v, want only the third", rest, restErr)
	}
}
