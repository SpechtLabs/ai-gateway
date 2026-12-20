package endpoint_test

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

// recorded reads a request as a coding agent really sent it, and names one
// of the models of the test.
func recorded(t *testing.T, name, model string) string {
	t.Helper()

	body, readErr := os.ReadFile("../../translate/testdata/requests/" + name)
	if readErr != nil {
		t.Fatal(readErr)
	}

	renamed, setErr := sjson.SetBytes(body, "model", model)
	if setErr != nil {
		t.Fatal(setErr)
	}

	// Codex was recorded in fast mode, which the gateway refuses for
	// another reason.
	if renamed, setErr = sjson.DeleteBytes(renamed, "service_tier"); setErr != nil {
		t.Fatal(setErr)
	}

	return string(renamed)
}

// Coding agents send a reasoning effort with every request, whatever the
// model. A model that doesn't reason refuses such a request, so the gateway
// leaves the effort out for it, says so in the usage event, and changes
// nothing else. A model that reasons gets the request as it came.
func TestEffortIsLeftOutForModelsThatDontReason(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		path     string
		request  string
		model    string
		upstream string
		gone     []string
		want     []string
	}{
		{
			name: "Claude Code to Claude", path: "/v1/messages", request: "messages/claude-code.json", model: "opus", upstream: "messages",
			gone: []string{"thinking", "output_config.effort"}, want: []string{"thinking", "output_config.effort"},
		},
		{
			name: "Codex to GPT", path: "/v1/responses", request: "responses/codex.json", model: "gpt", upstream: "responses",
			gone: []string{"reasoning", `include.#(=="reasoning.encrypted_content")`}, want: []string{"reasoning", "include.reasoning.encrypted_content"},
		},
		{
			name: "a chat agent to GPT", path: "/v1/chat/completions", request: "chat/agent.json", model: "gpt", upstream: "chat",
			gone: []string{"reasoning_effort"}, want: []string{"reasoning_effort"},
		},
		{
			name: "Claude Code to GPT", path: "/v1/messages", request: "messages/claude-code.json", model: "opus", upstream: "responses",
			gone: []string{"reasoning", `include.#(=="reasoning.encrypted_content")`}, want: []string{"reasoning", "include.reasoning.encrypted_content"},
		},
		{
			name: "a chat agent to Claude", path: "/v1/chat/completions", request: "chat/agent.json", model: "gpt", upstream: "messages",
			gone: []string{"thinking", "output_config.effort"}, want: []string{"output_config.effort"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// sent returns what the provider got, and what the event says
			// was left out.
			sent := func(reasons bool) (string, []string) {
				t.Helper()

				fleet := newFleet(respond(200, "application/json", `{}`), nil, func(settings *config.Config) {
					entry := priced(tc.model, "a-"+tc.model)
					entry.Formats, entry.Capabilities.Reasoning = []string{tc.upstream}, &reasons
					settings.Upstreams = map[string]config.Upstream{"a": {Models: []config.UpstreamModel{entry}}}
					settings.Routes = []config.Route{{Models: []string{"*"}, Upstreams: []string{"a"}}}
				})

				answer := fleet.post(t.Context(), tc.path, recorded(t, tc.request, tc.model))

				calls, settled := fleet.a.Calls(), fleet.store.Settlements()
				if len(calls) != 1 || len(settled) != 1 {
					t.Fatalf("%d calls and %d events, want one of each: %d %s", len(calls), len(settled), answer.Code, answer.Body)
				}

				return string(calls[0].Body), settled[0].Event.Dropped
			}

			whole, _ := sent(true)
			without, dropped := sent(false)

			for _, path := range tc.gone {
				if !gjson.Get(whole, path).Exists() {
					t.Errorf("the model that reasons didn't get %q, so this test shows nothing: %.300s", path, whole)
				}

				if gjson.Get(without, path).Exists() {
					t.Errorf("the model that doesn't reason got %q", path)
				}
			}

			for _, name := range tc.want {
				if !slices.Contains(dropped, name) {
					t.Errorf("the event lists %v as left out, want %q in it", dropped, name)
				}
			}

			// Nothing else differs.
			expected := whole
			for _, path := range tc.gone {
				// The recorded requests ask for nothing else in `include`.
				if strings.HasPrefix(path, "include.") {
					path = "include.0"
				}

				expected, _ = sjson.Delete(expected, path)
			}

			var got, want any
			if json.Unmarshal([]byte(without), &got) != nil || json.Unmarshal([]byte(expected), &want) != nil {
				t.Fatalf("not JSON: %.200s", without)
			}

			if !reflect.DeepEqual(got, want) {
				t.Errorf("more than the effort changed:\n got %.600s\nwant %.600s", without, expected)
			}
		})
	}
}
