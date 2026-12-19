package setup_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
)

var plan = setup.Plan{Gateway: "https://ai.example.com/", Program: "/opt/tools/aigw"}

func TestClaudeCode(t *testing.T) {
	t.Parallel()

	others := []setup.Model{{Name: "gpt-6.2-sol", Label: "GPT-6.2 Sol", Description: "OpenAI's flagship."}, {Name: "glm-5.3", Label: "GLM 5.3"}}

	cases := []struct {
		name     string
		existing string
		plan     setup.Plan
		want     []string
		gone     []string
	}{
		{name: "a new file", plan: plan, want: []string{
			`"apiKeyHelper": "/opt/tools/aigw token"`, `"ANTHROPIC_BASE_URL": "https://ai.example.com"`,
			`"CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1"`, `"CLAUDE_CODE_API_KEY_HELPER_TTL_MS": "50000"`,
		}, gone: []string{"modelPicker"}},
		{name: "other settings stay", existing: `{"theme":"dark","env":{"EDITOR":"hx","ANTHROPIC_BASE_URL":"https://old.example.com"},"apiKeyHelper":"old"}`, plan: plan,
			want: []string{`"theme": "dark"`, `"EDITOR": "hx"`, `"ANTHROPIC_BASE_URL": "https://ai.example.com"`}, gone: []string{"old"}},
		{name: "a path with a space is quoted", plan: setup.Plan{Gateway: "https://ai.example.com", Program: "/Users/Eva Example/bin/aigw"},
			want: []string{`"apiKeyHelper": "'/Users/Eva Example/bin/aigw' token"`}},
		{name: "models Claude Code wouldn't find", plan: setup.Plan{Gateway: plan.Gateway, Program: plan.Program, OtherModels: others}, want: []string{
			`"model": "gpt-6.2-sol"`, `"label": "GPT-6.2 Sol"`, `"description": "OpenAI's flagship."`, `"model": "glm-5.3"`,
		}},
		{name: "a second run replaces rows of the same model and keeps the person's", plan: setup.Plan{Gateway: plan.Gateway, Program: plan.Program, OtherModels: others[1:]},
			existing: `{"modelPicker":{"replaceBuiltInOptions":true,"options":[{"model":"mine","label":"Mine"},{"model":"glm-5.3","label":"an old label"}]}}`,
			want:     []string{`"model": "mine"`, `"label": "GLM 5.3"`, `"replaceBuiltInOptions": true`}, gone: []string{"an old label", "source"}},
		{name: "without other models the picker stays as it is", plan: plan, existing: `{"modelPicker":{"options":[{"model":"mine"}]}}`, want: []string{`"model": "mine"`}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			written, writeErr := setup.ClaudeCode([]byte(tc.existing), tc.plan)
			if writeErr != nil {
				t.Fatal(writeErr.Display())
			}

			for _, want := range tc.want {
				if !strings.Contains(string(written), want) {
					t.Errorf("no %s in\n%s", want, written)
				}
			}

			for _, gone := range tc.gone {
				if strings.Contains(string(written), gone) {
					t.Errorf("%s is still in\n%s", gone, written)
				}
			}

			again, _ := setup.ClaudeCode(written, tc.plan)
			if string(again) != string(written) {
				t.Errorf("a second run changed the file:\n%s", again)
			}
		})
	}

	if _, writeErr := setup.ClaudeCode([]byte("{broken"), plan); writeErr == nil {
		t.Error("a broken file was overwritten")
	}
}

func TestCodex(t *testing.T) {
	t.Parallel()

	tables := `[model_providers.aigw]
name = "AI gateway"
base_url = "https://ai.example.com/v1"
wire_api = "responses"

[model_providers.aigw.auth]
command = "/opt/tools/aigw"
args = ["token"]
refresh_interval_ms = 50000
`

	cases := []struct {
		name     string
		existing string
		want     string
	}{
		{name: "a new file", want: "model_provider = \"aigw\"\n\n" + tables},
		{name: "the person's settings and comments stay", existing: `# my setup
model = "gpt-6.2-sol"
model_provider = "openai" # was this

[tui]
theme = "dark"

[model_providers.other]
base_url = "https://other.example.com/v1"
`, want: `# my setup
model = "gpt-6.2-sol"
model_provider = "aigw"

[tui]
theme = "dark"

[model_providers.other]
base_url = "https://other.example.com/v1"

` + tables},
		{name: "an older entry is replaced, wherever it is", existing: `model_provider = "aigw"

[model_providers.aigw]
base_url = "http://old.example.com/v1"
env_key = "OLD_KEY"

[model_providers.aigw.auth]
command = "old"

[projects."/work"]
trust_level = "trusted"
model_provider = "kept, because it is in a table"
`, want: `model_provider = "aigw"

[projects."/work"]
trust_level = "trusted"
model_provider = "kept, because it is in a table"

` + tables},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			written := string(setup.Codex([]byte(tc.existing), plan))
			if written != tc.want {
				t.Errorf("got\n%s\nwant\n%s", written, tc.want)
			}

			if again := string(setup.Codex([]byte(written), plan)); again != written {
				t.Errorf("a second run changed the file:\n%s", again)
			}
		})
	}
}

func TestUpdate(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	lookup := func(name string) (string, bool) {
		if name == "CODEX_HOME" {
			return filepath.Join(home, "moved"), true
		}

		return "", false
	}

	claude, codex := setup.Path(setup.ClientClaudeCode, home, lookup), setup.Path(setup.ClientCodex, home, lookup)
	if claude != filepath.Join(home, ".claude", "settings.json") || codex != filepath.Join(home, "moved", "config.toml") {
		t.Fatalf("paths %s and %s", claude, codex)
	}

	dry, dryErr := setup.Update(setup.ClientClaudeCode, claude, plan, true)
	if _, statErr := os.Stat(claude); dryErr != nil || !dry.Changed || !strings.Contains(dry.Content, "apiKeyHelper") || statErr == nil {
		t.Fatalf("a dry run = %+v, %v, file exists: %t", dry, dryErr, statErr == nil)
	}

	for _, path := range []string{claude, codex} {
		client := setup.ClientClaudeCode
		if path == codex {
			client = setup.ClientCodex
		}

		first, firstErr := setup.Update(client, path, plan, false)
		if firstErr != nil || !first.Changed || first.Backup != "" {
			t.Fatalf("the first run = %+v, %v", first, firstErr)
		}

		if second, secondErr := setup.Update(client, path, plan, false); secondErr != nil || second.Changed {
			t.Errorf("the second run = %+v, %v", second, secondErr)
		}

		other := setup.Plan{Gateway: "https://other.example.com", Program: plan.Program}
		third, thirdErr := setup.Update(client, path, other, false)

		kept, _ := os.ReadFile(third.Backup)
		now, _ := os.ReadFile(path)

		if thirdErr != nil || !third.Changed || !strings.Contains(string(kept), "ai.example.com") || !strings.Contains(string(now), "other.example.com") {
			t.Errorf("a changed plan = %+v, %v", third, thirdErr)
		}

		if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
			t.Errorf("%s has the mode %v", path, info.Mode().Perm())
		}
	}
}

func TestFound(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]bool{"claude-opus-5-5": true, "eu.Anthropic.x": true, "gpt-6.2-sol": false, "auto": false} {
		if got := setup.Found(name); got != want {
			t.Errorf("Found(%q) = %t", name, got)
		}
	}
}
