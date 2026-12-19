package convert_test

import (
	"bytes"
	"slices"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/envelope"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/convert"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

func TestOrigins(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		body string
		want []envelope.Origin
	}{
		{name: "nothing sealed", body: `{"input":"hi"}`},
		{name: "in their order", body: `{"input":[{"a":"<foundry>"},{"a":"<bedrock>"}]}`, want: []envelope.Origin{foundry(), bedrock()}},
		{name: "repeats in a row count once", body: `{"input":["<foundry>","<foundry>","<bedrock>","<foundry>"]}`, want: []envelope.Origin{foundry(), bedrock(), foundry()}},
		{name: "inside arguments", body: `{"arguments":"{\"message\":\"<bedrock>\"}"}`, want: []envelope.Origin{bedrock()}},
		{name: "unreadable ones are skipped", body: `["<max>","<damaged>","<removed key>","<bedrock>"]`, want: []envelope.Origin{bedrock()}},
		{name: "cut off", body: `["aigw.sealed.v1.k.AAAA`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := convert.New(newSealer("k")).Origins([]byte(fill(t, tc.body)), "eva"); !slices.Equal(got, tc.want) {
				t.Errorf("Origins = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// Failover converts the same body for one upstream after another.
func TestRequestKeepsItsInput(t *testing.T) {
	t.Parallel()

	converter := convert.New(newSealer("k"))
	original := []byte(fill(t, `{"input":[{"type":"reasoning","encrypted_content":"<bedrock>"},{"type":"reasoning","encrypted_content":"<foundry>"},{"type":"compaction","encrypted_content":"<compaction>"},{"type":"function_call","arguments":"{\"message\":\"<bedrock>\"}"}],"model":"m"}`))

	// Spare capacity is where an append would write unnoticed.
	body := append(make([]byte, 0, 2*len(original)), original...)
	spare := body[len(body):cap(body)]
	first := map[string][]byte{}

	for range 2 {
		for _, target := range []envelope.Origin{bedrock(), foundry()} {
			converted, _, convertErr := converter.Request(convert.Request{Format: protocol.FormatResponses, Body: body, UserID: "eva", Target: target})
			if convertErr != nil {
				t.Fatal(convertErr)
			}

			if !bytes.Equal(body, original) || len(bytes.Trim(spare, "\x00")) > 0 {
				t.Fatalf("converting for %s changed the input", target.Upstream)
			}

			if before, isKnown := first[target.Upstream]; isKnown && !bytes.Equal(before, converted) {
				t.Errorf("the second conversion for %s differs:\n%s\n%s", target.Upstream, before, converted)
			}

			first[target.Upstream] = converted
		}
	}

	if bytes.Equal(first["bedrock"], first[foundry().Upstream]) {
		t.Error("both upstreams got the same body")
	}
}
