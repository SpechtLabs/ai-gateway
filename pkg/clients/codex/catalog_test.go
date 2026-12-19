package codex_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/clients/codex"
)

const openAIFile = `{"models":[
  {"slug":"gpt-6.2-sol","display_name":"GPT-6.2-Sol","description":"OpenAI's words","priority":2,"visibility":"hide","supported_in_api":false,
   "context_window":272000,"max_context_window":872000,"shell_type":"shell_command","tool_mode":"code_mode_only",
   "upgrade":{"model":"gpt-7"},"service_tiers":[{"id":"fast"}],
   "model_messages":{"instructions_template":"tuned for sol"}},
  {"no":"slug"}
]}`

func entries(t *testing.T, file string, models ...codex.Model) []codex.Entry {
	t.Helper()

	catalog, catalogErr := codex.New([]byte(file))
	if catalogErr != nil {
		t.Fatal(catalogErr.Display())
	}

	return catalog.Entries(models)
}

func TestEntries(t *testing.T) {
	t.Parallel()

	listed := entries(t, openAIFile,
		codex.Model{Name: "claude-opus-5-5", DisplayName: "Claude Opus 5.5", Description: "For hard problems.", ContextWindow: 1_000_000, Preference: 380, Settings: map[string]any{"responses_lite": true}},
		codex.Model{Name: "gpt-6.2-sol", ContextWindow: 400_000, Preference: 280, Default: true},
		codex.Model{Name: "gpt-6.3-sol-eu", DisplayName: "Sol in the EU", Description: "Stays in Europe.", ContextWindow: 128_000, Preference: 500, Settings: map[string]any{"base_model": "gpt-6.2-sol", "tool_mode": "direct"}},
		codex.Model{Name: "small"},
	)

	cases := []struct {
		name  string
		index int
		want  map[string]any
		gone  []string
	}{
		{name: "the default comes first and keeps what OpenAI tuned", index: 0, want: map[string]any{
			"slug": "gpt-6.2-sol", "display_name": "gpt-6.2-sol", "description": "OpenAI's words", "priority": 0.0, "visibility": "list", "supported_in_api": true,
			"context_window": 272000.0, "max_context_window": 400000.0, "tool_mode": "code_mode_only", "base_instructions": "tuned for sol",
		}, gone: []string{"upgrade", "service_tiers"}},
		{name: "a model can start from another one's entry", index: 1, want: map[string]any{
			"slug": "gpt-6.3-sol-eu", "display_name": "Sol in the EU", "description": "Stays in Europe.", "priority": 1.0,
			"context_window": 128000.0, "max_context_window": 128000.0, "tool_mode": "direct", "base_instructions": "tuned for sol",
		}, gone: []string{"base_model"}},
		{name: "an unknown model gets the general entry", index: 2, want: map[string]any{
			"slug": "claude-opus-5-5", "display_name": "Claude Opus 5.5", "description": "For hard problems.", "priority": 2.0, "visibility": "list",
			"context_window": 1000000.0, "shell_type": "shell_command", "use_responses_lite": true, "default_reasoning_level": "medium",
		}, gone: []string{"responses_lite"}},
		{name: "without a size Codex assumes one", index: 3, want: map[string]any{"slug": "small", "display_name": "small", "description": "", "priority": 3.0}, gone: []string{"context_window"}},
	}

	// Codex reads JSON, so compare what it would read.
	encoded, encodeErr := json.Marshal(listed)
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}

	var read []map[string]any
	if decodeErr := json.Unmarshal(encoded, &read); decodeErr != nil {
		t.Fatal(decodeErr)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			for key, want := range tc.want {
				if got := read[tc.index][key]; got != want {
					t.Errorf("%s = %v, want %v", key, got, want)
				}
			}

			for _, key := range tc.gone {
				if _, present := read[tc.index][key]; present {
					t.Errorf("%s should be left out", key)
				}
			}
		})
	}
}

// Codex refuses a list with an entry that lacks one of these.
func TestEveryEntryIsComplete(t *testing.T) {
	t.Parallel()

	required := []string{
		"slug", "display_name", "supported_reasoning_levels", "shell_type", "visibility", "supported_in_api", "priority",
		"support_verbosity", "truncation_policy", "experimental_supported_tools", "model_messages", "base_instructions",
	}

	for _, entry := range entries(t, "", codex.Model{Name: "anything"}) {
		for _, key := range required {
			if _, present := entry[key]; !present {
				t.Errorf("the general entry has no %s", key)
			}
		}

		if text, _ := entry["base_instructions"].(string); !strings.Contains(text, "coding agent") {
			t.Error("the general entry has no instructions")
		}
	}
}

func TestBadFiles(t *testing.T) {
	t.Parallel()

	for name, file := range map[string]string{"not JSON": "{", "no models": `{"models":[]}`, "no slugs": `{"models":[{"name":"x"}]}`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if _, catalogErr := codex.New([]byte(file)); catalogErr == nil {
				t.Error("the file was accepted")
			}
		})
	}
}

func TestAsks(t *testing.T) {
	t.Parallel()

	for query, want := range map[string]bool{"client_version=0.179.0": true, "limit=5&client_version=1": true, "": false, "limit=1000": false, "not_client_version=1": false} {
		if got := codex.Asks(query); got != want {
			t.Errorf("Asks(%q) = %t", query, got)
		}
	}

	if one, other := codex.ETag([]byte("a")), codex.ETag([]byte("b")); one == other || !strings.HasPrefix(one, `"`) {
		t.Errorf("tags %s and %s", one, other)
	}
}
