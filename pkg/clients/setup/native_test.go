package setup_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
)

// mixed are three models, one for each API a program can be told to speak.
func mixed() setup.Plan {
	return setup.Plan{Gateway: "https://ai.example.com", Program: "/opt/tools/aigw", Version: "1.2.3", Models: []setup.Model{
		{Name: "claude-opus-5-5", Label: "Claude Opus 5.5", Context: 1_000_000, Output: 128_000, API: setup.APIMessages},
		{Name: "gpt-6.2-sol", Label: "GPT-6.2 Sol", Context: 400_000, Output: 128_000, API: setup.APIResponses},
		{Name: "glm-5.3", Label: "GLM 5.3", Context: 200_000, Output: 32_000, API: setup.APIChat},
	}}
}

// with returns the plan with every model at one API.
func with(plan setup.Plan, api setup.API) setup.Plan {
	plan.Models = slices.Clone(plan.Models)
	for position := range plan.Models {
		plan.Models[position].API = api
	}

	return plan
}

func TestNative(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		formats []string
		want    setup.API
	}{
		{name: "a gateway that doesn't say", formats: nil, want: ""},
		{name: "messages", formats: []string{"messages"}, want: setup.APIMessages},
		{name: "responses before chat", formats: []string{"responses", "chat"}, want: setup.APIResponses},
		{name: "chat before responses", formats: []string{"chat", "responses"}, want: setup.APIChat},
		{name: "a format no program speaks, then one they do", formats: []string{"systemone", "messages"}, want: setup.APIMessages},
		{name: "only a format no program speaks", formats: []string{"systemone"}, want: setup.APIChat},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := setup.Native(tc.formats); got != tc.want {
				t.Errorf("Native(%q) = %q, want %q", tc.formats, got, tc.want)
			}
		})
	}
}

// The rule for the variable Zed reads a provider's key from, held to the
// two examples in Zed's documentation and to the names this package uses.
func TestZedVariable(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		want string
	}{
		{name: "my-gateway", want: "MY_GATEWAY_API_KEY"},
		{name: "Some Provider", want: "SOME_PROVIDER_API_KEY"},
		{name: "aigw", want: setup.TokenVariable},
		{name: "aigw-claude", want: "AIGW_CLAUDE_API_KEY"},
		{name: "myGateway_2", want: "MY_GATEWAY_2_API_KEY"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := setup.ZedVariable(tc.name); got != tc.want {
				t.Errorf("ZedVariable(%q) = %q, want %q", tc.name, got, tc.want)
			}
		})
	}

	if got, want := setup.Variables(), []string{setup.TokenVariable, "AIGW_CLAUDE_API_KEY"}; !slices.Equal(got, want) {
		t.Errorf("Variables() = %q, want %q", got, want)
	}
}

// TestNativeAPIs checks what each program is told about a model with the
// Messages API and one with the Responses API, that a model which turns to
// chat completions loses the word again, and that a gateway which says
// nothing leaves a person's own choice alone.
func TestNativeAPIs(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		client setup.Client
		// want is in the file for the three models, in this order.
		want []string
		// gone is in no file once every model has chat completions.
		gone []string
		// chat is in the file once every model has chat completions.
		chat string
	}{
		{
			name: "opencode", client: setup.OpenCode{},
			want: []string{`"package": "@opencode/ai/providers/openai-compatible",`, `"package": "@opencode/ai/providers/anthropic-compatible"`, `"package": "@opencode/ai/providers/openai-compatible/responses"`},
			gone: []string{"anthropic-compatible", "openai-compatible/responses"},
		},
		{
			name: "kilo", client: setup.KiloCode{},
			want: []string{`"npm": "@ai-sdk/openai-compatible",`, `"npm": "@ai-sdk/anthropic"`, `"npm": "@ai-sdk/openai"` + "\n"},
			gone: []string{"@ai-sdk/anthropic", `"@ai-sdk/openai"`, `"provider": {}`, `"provider": {` + "\n          }"},
		},
		{
			name: "pi", client: setup.Pi{},
			want: []string{`"api": "openai-completions",`, `"api": "anthropic-messages"`, `"baseUrl": "https://ai.example.com"`, `"api": "openai-responses"`},
			gone: []string{"anthropic-messages", "openai-responses", `"baseUrl": "https://ai.example.com"`},
		},
		{
			name: "zed", client: setup.Zed{},
			want: []string{
				`"api_url": "https://ai.example.com/v1"`, `"chat_completions": false`,
				`"anthropic_compatible": {`, `"aigw-claude": {`, `"api_url": "https://ai.example.com"`, `"prompt_caching": true`,
			},
			gone: []string{"anthropic_compatible", "aigw-claude", `"chat_completions": false`, "prompt_caching"},
			chat: `"chat_completions": true`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			first, record, applyErr := tc.client.Apply(nil, mixed(), setup.Record{})
			if applyErr != nil {
				t.Fatal(applyErr.Display())
			}

			position := 0

			for _, want := range tc.want {
				found := strings.Index(string(first)[position:], want)
				if found < 0 {
					t.Fatalf("the file lacks %s, or has it too early:\n%s", want, first)
				}

				position += found + len(want)
			}

			if again, _, _ := tc.client.Apply(first, mixed(), record); string(again) != string(first) {
				t.Errorf("a second Apply changed the file:\n%s", again)
			}

			// A gateway that names no formats leaves the choices as they are.
			if silent, _, _ := tc.client.Apply(first, with(mixed(), ""), record); string(silent) != string(first) {
				t.Errorf("Apply for a gateway that names no formats changed the file:\n%s", silent)
			}

			plain, later, plainErr := tc.client.Apply(first, with(mixed(), setup.APIChat), record)
			if plainErr != nil {
				t.Fatal(plainErr.Display())
			}

			for _, gone := range tc.gone {
				if strings.Contains(string(plain), gone) {
					t.Errorf("with chat completions for every model the file still has %s:\n%s", gone, plain)
				}
			}

			if !strings.Contains(string(plain), tc.chat) || strings.Count(string(plain), `"claude-opus-5-5"`) != 1 {
				t.Errorf("with chat completions for every model the file is:\n%s", plain)
			}

			// What a fresh file gets for chat completions is what is left.
			if fresh, _, _ := tc.client.Apply(nil, with(mixed(), ""), setup.Record{}); tc.chat == "" && string(fresh) != string(plain) {
				t.Errorf("the file differs from one that never had another API:\n%s\nwant\n%s", plain, fresh)
			}

			for name, removes := range map[string]setup.Record{"with the Record": later, "without the Record": {}} {
				removed, removeErr := tc.client.Remove(first, removes)
				if removeErr != nil || strings.Contains(string(removed), "aigw") || strings.Contains(string(removed), "example.com") {
					t.Errorf("Remove %s left the gateway in the file: %v\n%s", name, removeErr, removed)
				}
			}
		})
	}
}

// A person who names another package for a model keeps it: only the words
// this package writes are taken out again.
func TestNativeKeepsOwnChoice(t *testing.T) {
	t.Parallel()

	own := `{
  "providers": {
    "aigw": {
      "models": {
        "glm-5.3": {
          "package": "@acme/opencode-provider"
        }
      }
    }
  }
}
`

	written, _, applyErr := setup.OpenCode{}.Apply([]byte(own), mixed(), setup.Record{})
	if applyErr != nil || !strings.Contains(string(written), `"package": "@acme/opencode-provider"`) {
		t.Errorf("Apply wrote, with %v:\n%s", applyErr, written)
	}
}

// Zed needs the abilities of a model all at once. Those this package had
// to assume stay as a person corrected them.
func TestZedKeepsCorrectedAbilities(t *testing.T) {
	t.Parallel()

	first, record, applyErr := setup.Zed{}.Apply(nil, mixed(), setup.Record{})
	if applyErr != nil {
		t.Fatal(applyErr.Display())
	}

	corrected := strings.Replace(string(first), `"images": false`, `"images": true`, 2)
	if corrected == string(first) {
		t.Fatalf("the file has no abilities to correct:\n%s", first)
	}

	if again, _, _ := (setup.Zed{}).Apply([]byte(corrected), mixed(), record); string(again) != corrected {
		t.Errorf("Apply changed corrected abilities:\n%s", again)
	}
}

// TestAbilities checks that each program is told what a model can do in
// its own words, that nothing is said where the gateway says nothing, and
// that what a person corrects stays.
func TestAbilities(t *testing.T) {
	t.Parallel()

	yes, no := true, false
	able := setup.Plan{Gateway: "https://ai.example.com", Program: "/opt/tools/aigw", Models: []setup.Model{
		{Name: "claude-opus-5-5", API: setup.APIMessages, Context: 1_000_000, Output: 128_000, Vision: &yes, PDF: &yes, Tools: &yes, Reasoning: &yes},
		{Name: "glm-5.3", API: setup.APIChat, Context: 200_000, Output: 32_000, Vision: &no, Tools: &no, Reasoning: &no},
	}}

	cases := []struct {
		name   string
		client setup.Client
		// want is in the file, in this order: the first model's, then the
		// second's.
		want []string
		// words are in no file for a gateway that says nothing.
		words []string
		// corrected is one of the values, and what a person makes of it.
		corrected [2]string
	}{
		{
			name: "opencode", client: setup.OpenCode{},
			want:      []string{`"tools": true`, `"input": ["text","image","pdf"]`, `"output": ["text"]`, `"tools": false`, `"input": ["text"]`},
			words:     []string{"capabilities"},
			corrected: [2]string{`"tools": false`, `"tools": true`},
		},
		{
			name: "kilo", client: setup.KiloCode{},
			want:      []string{`"tool_call": true`, `"reasoning": true`, `"attachment": true`, `"input": ["text","image","pdf"]`, `"tool_call": false`, `"reasoning": false`, `"attachment": false`, `"input": ["text"]`},
			words:     []string{"tool_call", "reasoning", "attachment", "modalities"},
			corrected: [2]string{`"attachment": false`, `"attachment": true`},
		},
		{
			name: "pi", client: setup.Pi{},
			want:      []string{`"input": ["text","image"]`, `"reasoning": true`, `"input": ["text"]`, `"reasoning": false`},
			words:     []string{`"input"`, "reasoning"},
			corrected: [2]string{`"reasoning": false`, `"reasoning": true`},
		},
		{
			name: "zed", client: setup.Zed{},
			// The model with chat completions comes first: it is at the
			// provider for the OpenAI API, which is written first.
			want:      []string{`"tools": false`, `"images": false`, `"parallel_tool_calls": false`, `"tools": true`, `"images": true`, `"prompt_caching": true`},
			words:     []string{"parallel_tool_calls", `"images": true`},
			corrected: [2]string{`"tools": false`, `"tools": true`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			first, record, applyErr := tc.client.Apply(nil, able, setup.Record{})
			if applyErr != nil {
				t.Fatal(applyErr.Display())
			}

			// The layout of a list is the editor's business.
			squeeze := func(text string) string { return strings.Join(strings.Fields(text), "") }
			position, packed := 0, squeeze(string(first))

			for _, want := range tc.want {
				want = squeeze(want)

				found := strings.Index(packed[position:], want)
				if found < 0 {
					t.Fatalf("the file lacks %s, or has it too early:\n%s", want, first)
				}

				position += found + len(want)
			}

			silent := able
			silent.Models = []setup.Model{{Name: "claude-opus-5-5", API: setup.APIMessages, Context: 1_000_000}, {Name: "glm-5.3", API: setup.APIChat, Context: 200_000}}

			unknown, _, unknownErr := tc.client.Apply(nil, silent, setup.Record{})
			if unknownErr != nil {
				t.Fatal(unknownErr.Display())
			}

			for _, word := range tc.words {
				if strings.Contains(string(unknown), word) {
					t.Errorf("the file says %s although the gateway says nothing:\n%s", word, unknown)
				}
			}

			corrected := strings.Replace(string(first), tc.corrected[0], tc.corrected[1], 1)
			if corrected == string(first) {
				t.Fatalf("the file has no %s to correct:\n%s", tc.corrected[0], first)
			}

			if again, _, _ := tc.client.Apply([]byte(corrected), able, record); string(again) != corrected {
				t.Errorf("Apply changed what a person corrected:\n%s", again)
			}
		})
	}
}

func TestAble(t *testing.T) {
	t.Parallel()

	listed := map[string]bool{"vision": true, "tools": false}

	if vision := setup.Able(listed, "vision"); vision == nil || !*vision {
		t.Errorf("Able(vision) = %v, want true", vision)
	}

	if tools := setup.Able(listed, "tools"); tools == nil || *tools {
		t.Errorf("Able(tools) = %v, want false", tools)
	}

	if pdf := setup.Able(listed, "pdf"); pdf != nil {
		t.Errorf("Able(pdf) = %v, want nothing", *pdf)
	}
}

// The note on Zed's version comes with the provider it is about.
func TestZedSaysWhichVersionListsClaude(t *testing.T) {
	t.Parallel()

	started := func(name string) (string, bool) { return "a-token", slices.Contains(setup.Variables(), name) }

	for _, tc := range []struct {
		name string
		plan setup.Plan
		want int
	}{
		{name: "with a model at the Messages API", plan: mixed(), want: 1},
		{name: "without one", plan: with(mixed(), setup.APIChat), want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			written, _, applyErr := setup.Zed{}.Apply(nil, tc.plan, setup.Record{})
			if applyErr != nil {
				t.Fatal(applyErr.Display())
			}

			findings := setup.Zed{}.Check(written, tc.plan, started)
			if len(findings) != tc.want || tc.want == 1 && (findings[0].Severity != setup.Note || !strings.Contains(findings[0].Text, "version 1.8")) {
				t.Errorf("Check() = %+v, want %d notes about Zed 1.8", findings, tc.want)
			}
		})
	}
}

// TestAbilitiesFollowTheGateway checks that a line this package wrote
// changes when the gateway learns better, that a line a person changed
// stays theirs from then on, and that a file whose Record is lost counts as
// the person's.
func TestAbilitiesFollowTheGateway(t *testing.T) {
	t.Parallel()

	yes, no := true, false

	seeing := func(vision *bool) setup.Plan {
		return setup.Plan{Gateway: "https://ai.example.com", Program: "/opt/tools/aigw", Models: []setup.Model{
			{Name: "glm-5.3", API: setup.APIChat, Context: 200_000, Output: 32_000, Vision: vision, Tools: &yes},
		}}
	}

	cases := []struct {
		name   string
		client setup.Client
		// blind and sighted are in the file for a model that reads no
		// images and for one that does.
		blind, sighted string
		// own is what a person makes of blind, and it is neither.
		own string
	}{
		{name: "opencode", client: setup.OpenCode{}, blind: `"input":["text"]`, sighted: `"input":["text","image"]`, own: `"input":["text","audio"]`},
		{name: "kilo", client: setup.KiloCode{}, blind: `"input":["text"]`, sighted: `"input":["text","image"]`, own: `"input":["text","video"]`},
		{name: "pi", client: setup.Pi{}, blind: `"input":["text"]`, sighted: `"input":["text","image"]`, own: `"input":["image"]`},
		{name: "zed", client: setup.Zed{}, blind: `"images":false`, sighted: `"images":true`, own: `"images":"sometimes"`},
	}

	squeeze := func(text []byte) string { return strings.Join(strings.Fields(string(text)), "") }

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			first, record, applyErr := tc.client.Apply(nil, seeing(&no), setup.Record{})
			if applyErr != nil || !strings.Contains(squeeze(first), tc.blind) {
				t.Fatalf("Apply wrote, with %v:\n%s", applyErr, first)
			}

			second, later, laterErr := tc.client.Apply(first, seeing(&yes), record)
			if laterErr != nil || !strings.Contains(squeeze(second), tc.sighted) {
				t.Errorf("the file didn't follow the gateway: %v\n%s", laterErr, second)
			}

			if back, _, _ := tc.client.Apply(second, seeing(&no), later); !strings.Contains(squeeze(back), tc.blind) {
				t.Errorf("the file didn't follow the gateway back:\n%s", back)
			}

			// The same change without the Record: the line is the person's.
			if lost, _, _ := tc.client.Apply(first, seeing(&yes), setup.Record{}); !strings.Contains(squeeze(lost), tc.blind) {
				t.Errorf("a line no run recorded was overwritten:\n%s", lost)
			}

			// A person writes their own value in the file's own layout.
			edited := strings.Replace(squeeze(first), tc.blind, tc.own, 1)

			kept, mine, keepErr := tc.client.Apply([]byte(edited), seeing(&yes), record)
			if keepErr != nil || !strings.Contains(squeeze(kept), tc.own) {
				t.Fatalf("a person's value was overwritten: %v\n%s", keepErr, kept)
			}

			// It stays theirs when the gateway changes its mind again.
			if still, _, _ := tc.client.Apply(kept, seeing(&no), mine); !strings.Contains(squeeze(still), tc.own) {
				t.Errorf("a person's value was overwritten on the run after:\n%s", still)
			}
		})
	}
}
