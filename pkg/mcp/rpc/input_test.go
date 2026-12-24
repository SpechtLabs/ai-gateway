package rpc_test

import (
	"encoding/json"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
)

func TestInput(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		capabilities string
		want         rpc.Input
	}{
		{name: "nothing", capabilities: `{}`},
		{name: "no capabilities at all", capabilities: ``},
		{name: "other capabilities", capabilities: `{"roots":{}}`},
		{name: "the empty object of the first revision with forms", capabilities: `{"elicitation":{}}`, want: rpc.InputForm},
		{name: "forms", capabilities: `{"elicitation":{"form":{}}}`, want: rpc.InputForm},
		{name: "links only", capabilities: `{"elicitation":{"url":{}}}`, want: rpc.InputURL},
		{name: "both", capabilities: `{"elicitation":{"form":{},"url":{}}}`, want: rpc.InputForm | rpc.InputURL},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := rpc.InputOf(json.RawMessage(tc.capabilities))
			if got != tc.want {
				t.Fatalf("InputOf(%s) = %d, want %d", tc.capabilities, got, tc.want)
			}

			// What the gateway declares for the client reads the same.
			if again := rpc.InputOf(got.Capabilities()); again != got {
				t.Errorf("InputOf(%s) = %d, want %d", got.Capabilities(), again, got)
			}
		})
	}
}
