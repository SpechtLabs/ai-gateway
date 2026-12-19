package scan_test

import (
	"encoding/json"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

func TestEdit(t *testing.T) {
	t.Parallel()

	const body = "{ \"a\" : 1.0,\"b\":[\"é <x>\"],\n  \"c\":{\"a\":2} }"

	cases := []struct {
		name    string
		body    string
		changes []scan.Change
		want    string
	}{
		{"nothing", body, nil, body},
		{"same value", body, []scan.Change{{Name: "a", Raw: "1.0"}}, body},
		{"set", body, []scan.Change{scan.Text("b", "x<y")}, "{ \"a\" : 1.0,\"b\":\"x\\u003cy\",\n  \"c\":{\"a\":2} }"},
		{"remove the first", body, []scan.Change{{Name: "a"}}, "{ \"b\":[\"é <x>\"],\n  \"c\":{\"a\":2} }"},
		{"remove the middle", body, []scan.Change{{Name: "b"}}, "{ \"a\" : 1.0,\"c\":{\"a\":2} }"},
		{"remove the last", body, []scan.Change{{Name: "c"}}, "{ \"a\" : 1.0,\"b\":[\"é <x>\"] }"},
		{"remove a missing one", body, []scan.Change{{Name: "x"}}, body},
		{"add", body, []scan.Change{{Name: "x", Raw: "true"}}, "{ \"a\" : 1.0,\"b\":[\"é <x>\"],\n  \"c\":{\"a\":2},\"x\":true}"},
		{"remove neighbors", `{"a":1,"b":2,"c":3}`, []scan.Change{{Name: "c"}, {Name: "b"}}, `{"a":1}`},
		{"remove everything", `{"a":1,"b":2}`, []scan.Change{{Name: "a"}, {Name: "b"}}, `{}`},
		{"replace everything", `{"a":1}`, []scan.Change{{Name: "a"}, {Name: "b", Raw: "2"}}, `{"b":2}`},
		{"all at once", `{"a":1,"b":2,"c":3}`, []scan.Change{{Name: "d", Raw: "4"}, {Name: "c", Raw: "0"}, {Name: "a"}}, `{"b":2,"c":0,"d":4}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			source := []byte(tc.body)

			object, parseErr := scan.Parse(source)
			if parseErr != nil {
				t.Fatal(parseErr)
			}

			got := object.Edit(tc.changes...)
			if !json.Valid(got) || string(source) != tc.body {
				t.Fatalf("got %s, and the source is now %s", got, source)
			}

			if string(got) != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}
