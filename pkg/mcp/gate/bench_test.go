package gate_test

import (
	"encoding/json"
	"strings"
	"testing"
)

// The gate runs for every tool call and once per tool for every list, so
// both are measured: a call with a kilobyte of arguments, and a list of
// the three tools of the test's server.
func BenchmarkCall(b *testing.B) {
	checking := newGate(b, true)
	who := asking("tracker", "engineering")
	arguments := json.RawMessage(`{"base":"develop","title":"` + strings.Repeat("words and more words ", 48) + `"}`)

	b.ReportAllocs()
	b.SetBytes(int64(len(arguments)))

	for b.Loop() {
		if verdict := checking.Call(b.Context(), who, "merge", arguments); verdict.Refused {
			b.Fatal(verdict.Refusal)
		}
	}
}

func BenchmarkList(b *testing.B) {
	checking := newGate(b, true)
	who := asking("tracker", "engineering")

	b.ReportAllocs()

	for b.Loop() {
		if listed := checking.List(b.Context(), who); len(listed) != 3 {
			b.Fatal(len(listed))
		}
	}
}
