package wire_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

func TestQuote(t *testing.T) {
	t.Parallel()

	for _, value := range []string{"", "plain", "\"\\/\b\f\n\r\t\x00\x1f\x7f", "ä🌞 <&>", "a\xffb\xc3"} {
		var got string
		if parseErr := json.Unmarshal([]byte(wire.Quote(value)), &got); parseErr != nil {
			t.Fatalf("%q: %v", value, parseErr)
		}

		if want := strings.ToValidUTF8(value, "�"); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// TestPartial cuts JSON at every byte and compares the pieces to the value.
func TestPartial(t *testing.T) {
	t.Parallel()

	tests := []struct{ name, raw, want string }{
		{"plain", `{"input":"abc"}`, "abc"},
		{"spaces", "{ \"input\" :\n \"abc\" }", "abc"},
		{"escapes", `{"input":"a\n\"\\\/é🌞b"}`, "a\n\"\\/é🌞b"},
		{"empty", `{"input":""}`, ""},
		{"another field first", `{"why":"x","input":"abc"}`, "abc"},
		{"not the schema", `{"patch":"abc"}`, `{"patch":"abc"}`},
		{"cut off", `{"input":"abc\`, "abc"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			for cut := range len(test.raw) + 1 {
				partial := wire.NewPartial("input")
				got := partial.Write(test.raw[:cut]) + partial.Write(test.raw[cut:])

				rest, whole := partial.Finish()
				if got+rest != test.want || whole != test.want {
					t.Errorf("cut at %d: the pieces are %q, the whole is %q, want %q", cut, got+rest, whole, test.want)
				}
			}
		})
	}
}

func TestEvents(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"one", "data: a\n\n", "a"},
		{"names, comments and other fields", ": x\nevent: e\nid: 1\ndata: a\n\n", "a"},
		{"no space", "data:a\n\n", "a"},
		{"several lines", "data: a\ndata: b\n\n", "a\nb"},
		{"carriage returns", "data: a\r\n\r\ndata: b\r\n\r\n", "a|b"},
		{"missing end", "data: a\n\ndata: b", "a|b"},
		{"nothing", "\n\n", ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			for cut := range len(test.input) + 1 {
				var got []string

				events := wire.NewEvents(func(data []byte) { got = append(got, string(data)) })
				events.Feed([]byte(test.input[:cut]))
				events.Feed([]byte(test.input[cut:]))
				events.Flush()

				if joined := strings.Join(got, "|"); joined != test.want {
					t.Errorf("cut at %d: got %q, want %q", cut, joined, test.want)
				}
			}
		})
	}
}

func TestHugeEvent(t *testing.T) {
	t.Parallel()

	events := wire.NewEvents(func([]byte) { t.Error("the event was passed on") })
	chunk := []byte(strings.Repeat("a", 1<<20))

	events.Feed([]byte("data: "))

	for range 17 {
		if !events.Feed(chunk) {
			events.Flush()

			return
		}
	}

	t.Error("the event was not refused")
}
