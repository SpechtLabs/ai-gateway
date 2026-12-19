package ir_test

import (
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

func TestFlatNames(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("x", 80)

	tests := []struct {
		name ir.ToolName
		want string
	}{
		{ir.ToolName{Name: "read"}, "read"},
		{ir.ToolName{Namespace: "files", Name: "read"}, "files__read"},
		{ir.ToolName{Namespace: "functions", Name: "read"}, "read"},
	}

	for _, test := range tests {
		if got := test.name.Flat(64); got != test.want {
			t.Errorf("%v gives %q, want %q", test.name, got, test.want)
		}
	}

	seen := map[string]bool{}

	for _, name := range []string{long + "a", long + "b", "with space", "with.dot"} {
		flat := ir.ToolName{Name: name}.Flat(64)
		if len(flat) > 64 || strings.ContainsAny(flat, " .") || seen[flat] {
			t.Errorf("%q gives %q", name, flat)
		}

		seen[flat] = true
	}
}

// TestSameName checks that two tools which end up with one name are refused.
// The answer could not be assigned.
func TestSameName(t *testing.T) {
	t.Parallel()

	tools := []ir.Tool{
		{Kind: ir.ToolFunction, Name: ir.ToolName{Namespace: "a", Name: "b"}},
		{Kind: ir.ToolFunction, Name: ir.ToolName{Name: "a__b"}},
	}
	if _, problem := ir.Flatten(tools, 64); problem == nil {
		t.Error("both tools were accepted")
	}
}

func TestCallID(t *testing.T) {
	t.Parallel()

	if got := ir.CallID("call_1-A"); got != "call_1-A" {
		t.Errorf("a valid ID became %q", got)
	}

	long := "call|" + strings.Repeat("x", 100)
	if got := ir.CallID(long); len(got) > 64 || strings.Contains(got, "|") || got != ir.CallID(long) || got == ir.CallID(long+"x") {
		t.Errorf("got %q", got)
	}
}

func TestEnvelope(t *testing.T) {
	t.Parallel()

	packed := ir.Pack(ir.ClaudePrefix, `{"a":1}`)
	if raw, ours := ir.Unpack(ir.ClaudePrefix, packed); !ours || raw != `{"a":1}` {
		t.Errorf("got %q, %t", raw, ours)
	}

	for _, foreign := range []string{"", "gAAAA", "aigw.claude.v1:%%%", "aigw.claude.v1:bm8=", ir.Pack(ir.OpenAIPrefix, `{}`)} {
		if raw, ours := ir.Unpack(ir.ClaudePrefix, foreign); ours {
			t.Errorf("%q was unpacked to %q", foreign, raw)
		}
	}
}

// TestSequence mixes two blocks. They must come out one after the other.
func TestSequence(t *testing.T) {
	t.Parallel()

	var got []string

	sequence := ir.NewSequence(func(event ir.Event) { got = append(got, string(event.Kind)+event.Text) })
	for _, step := range []struct {
		key  int
		kind ir.EventKind
		text string
	}{
		{1, ir.EventOpen, "1"}, {2, ir.EventOpen, "2"}, {2, ir.EventDelta, "b"}, {1, ir.EventDelta, "a"},
		{2, ir.EventClose, "2"}, {1, ir.EventClose, "1"},
	} {
		sequence.Send(step.key, ir.Event{Kind: step.kind, Text: step.text})
	}

	if order := strings.Join(got, " "); order != "open1 deltaa close1 open2 deltab close2" {
		t.Errorf("the order is %s", order)
	}
}
