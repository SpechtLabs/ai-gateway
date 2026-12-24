package endpoint

import (
	"io"
	"strings"
	"testing"
)

func TestReadEvents(t *testing.T) {
	t.Parallel()

	const progress = `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1}}`

	cases := []struct {
		name    string
		stream  string
		methods []string
		raw     []string
	}{
		{name: "nothing"},
		{name: "one event", stream: "event: message\ndata: " + progress + "\n\n", methods: []string{"notifications/progress"}, raw: []string{"event: message\ndata: " + progress + "\n\n"}},
		{name: "a comment between two events", stream: "data: " + progress + "\n\n: keepalive\n\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{}}\n\n",
			methods: []string{"notifications/progress", "", ""}, raw: []string{"data: " + progress + "\n\n", ": keepalive\n\n", "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{}}\n\n"}},
		{name: "lines that end the other way", stream: "data: " + progress + "\r\n\r\n", methods: []string{"notifications/progress"}, raw: []string{"data: " + progress + "\r\n\r\n"}},
		{name: "data over two lines", stream: "data: {\"jsonrpc\":\"2.0\",\ndata: \"method\":\"ping\",\"id\":7}\n\n", methods: []string{"ping"},
			raw: []string{"data: {\"jsonrpc\":\"2.0\",\ndata: \"method\":\"ping\",\"id\":7}\n\n"}},
		{name: "a stream that stops in an event", stream: "data: " + progress + "\n\ndata: {\"jsonrpc\"", methods: []string{"notifications/progress", ""},
			raw: []string{"data: " + progress + "\n\n", "data: {\"jsonrpc\""}},
		{name: "empty lines in a row", stream: "\n\n\ndata: " + progress + "\n\n\n", methods: []string{"notifications/progress"}, raw: []string{"data: " + progress + "\n\n"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			src := follow(io.NopCloser(strings.NewReader(tc.stream)))
			defer src.close()

			var methods, raw []string

			for next := range src.events {
				methods, raw = append(methods, next.message.Method), append(raw, string(next.raw))
			}

			if strings.Join(methods, "|") != strings.Join(tc.methods, "|") {
				t.Errorf("methods = %q, want %q", methods, tc.methods)
			}

			if strings.Join(raw, "|") != strings.Join(tc.raw, "|") {
				t.Errorf("events = %q, want %q", raw, tc.raw)
			}
		})
	}
}

// One event with a tool result of 2 KiB, a hundred times.
func BenchmarkReadEvents(b *testing.B) {
	one := "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{\"text\":\"" + strings.Repeat("x", 2048) + "\"}}\n\n"
	stream := strings.Repeat(one, 100)

	b.ReportAllocs()
	b.SetBytes(int64(len(stream)))

	for b.Loop() {
		src := follow(io.NopCloser(strings.NewReader(stream)))

		for next := range src.events {
			_ = next
		}

		src.close()
	}
}
