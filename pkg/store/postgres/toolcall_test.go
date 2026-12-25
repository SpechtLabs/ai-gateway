package postgres_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// TestCalls stores records of tool calls, lists them by every filter and
// through more than one page, and deletes the old ones.
func TestCalls(t *testing.T) {
	database := postgrestest.New(t)

	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	calls := make([]state.ToolCall, 0, 62)

	for index := range 60 {
		calls = append(calls, state.ToolCall{
			ID: uuid.Must(uuid.NewV7()).String(), At: now.Add(-time.Duration(index) * time.Minute), User: "entra:eva", Client: "claude-code",
			Server: "tracker", Tool: "read", Decision: state.CallAllowed, Status: 200, DurationMillis: 40, ArgumentBytes: 12,
		})
	}

	// A zero byte in the name of a tool is what a client can send and
	// Postgres can't keep.
	refused := state.ToolCall{
		ID: uuid.Must(uuid.NewV7()).String(), At: now.Add(-30 * time.Second), User: "entra:sam", Session: "s-1", Server: "tracker", Tool: "dro\x00p",
		Decision: state.CallDenied, Reason: "not_approved", Status: 200,
	}
	old := state.ToolCall{
		ID: uuid.Must(uuid.NewV7()).String(), At: now.Add(-100 * 24 * time.Hour), User: "entra:sam", Server: "wiki", Tool: "search",
		Decision: state.CallRedacted, Reason: "secret_found", Secrets: []string{"github-token"}, Status: 200,
	}

	calls = append(calls, refused, old)

	if saveErr := database.SaveCalls(t.Context(), calls); saveErr != nil {
		t.Fatalf("SaveCalls() = %v", saveErr)
	}

	// Two workers store the same ones.
	if saveErr := database.SaveCalls(t.Context(), calls[:5]); saveErr != nil {
		t.Fatalf("SaveCalls() again = %v", saveErr)
	}

	count := func(filter store.CallFilter) int {
		t.Helper()

		total := 0

		for {
			page, readErr := database.Calls(t.Context(), filter)
			if readErr != nil {
				t.Fatalf("Calls(%+v) = %v", filter, readErr)
			}

			for index := 1; index < len(page.Items); index++ {
				if page.Items[index].At.After(page.Items[index-1].At) {
					t.Fatalf("Calls(%+v) is not the newest first", filter)
				}
			}

			total += len(page.Items)

			if page.NextPage == "" {
				return total
			}

			filter.Page = page.NextPage
		}
	}

	cases := []struct {
		name   string
		filter store.CallFilter
		want   int
	}{
		{name: "everything", want: 62},
		{name: "one person", filter: store.CallFilter{User: "entra:sam"}, want: 2},
		{name: "one server", filter: store.CallFilter{Server: "tracker"}, want: 61},
		{name: "one tool", filter: store.CallFilter{Server: "tracker", Tool: "read"}, want: 60},
		{name: "one decision", filter: store.CallFilter{Decision: state.CallDenied}, want: 1},
		{name: "one session", filter: store.CallFilter{Session: "s-1"}, want: 1},
		{name: "a session nobody had", filter: store.CallFilter{Session: "s-2"}},
		{name: "a time", filter: store.CallFilter{From: now.Add(-10 * time.Minute), To: now.Add(time.Minute)}, want: 12},
		{name: "nothing", filter: store.CallFilter{Server: "none"}},
	}

	for _, tc := range cases {
		if got := count(tc.filter); got != tc.want {
			t.Errorf("%s: %d calls, want %d", tc.name, got, tc.want)
		}
	}

	first, firstErr := database.Calls(t.Context(), store.CallFilter{Decision: state.CallRedacted})
	if firstErr != nil || len(first.Items) != 1 || !reflect.DeepEqual(first.Items[0].ToolCall, old) {
		t.Errorf("Calls() = %+v, %v, want the call as it was stored", first.Items, firstErr)
	}

	if page, pageErr := database.Calls(t.Context(), store.CallFilter{Page: "nonsense"}); pageErr == nil {
		t.Errorf("Calls() with a page that is none = %+v", page)
	}

	if expireErr := database.ExpireCalls(t.Context(), now.Add(-90*24*time.Hour)); expireErr != nil {
		t.Fatalf("ExpireCalls() = %v", expireErr)
	}

	if left := count(store.CallFilter{}); left != 61 {
		t.Errorf("%d calls are left after the old one was deleted, want 61", left)
	}
}
