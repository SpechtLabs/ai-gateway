package journal_test

import (
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/journal"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

// BenchmarkRecord measures what a record costs the call it belongs to:
// the hand-over, not the write to Redis, which happens behind it.
func BenchmarkRecord(b *testing.B) {
	recorder := journal.New(&statemocks.Calls{})
	call := state.ToolCall{
		ID: "019b76da-a800-7a1a-8000-0000000000d4", At: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC), User: "entra:eva", Client: "claude-code",
		Server: "tracker", Tool: "read", Decision: state.CallAllowed, Status: 200, DurationMillis: 40, ArgumentBytes: 1024,
	}

	b.ReportAllocs()

	for b.Loop() {
		recorder.Record(b.Context(), call)
	}

	recorder.Wait(b.Context())
}
