package setup_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
)

var (
	others = []setup.Model{
		{Name: "claude-opus-5-5", Label: "Claude Opus 5.5"},
		{Name: "gpt-6.2-sol", Label: "GPT-6.2 Sol", Description: "OpenAI's flagship."},
		{Name: "glm-5.3", Label: "GLM 5.3"},
	}

	plan = setup.Plan{Gateway: "https://ai.example.com/", Program: "/opt/tools/aigw", Models: others}
)

const codexTables = `[model_providers.aigw]
name = "AI gateway"
base_url = "https://ai.example.com/v1"
wire_api = "responses"

[model_providers.aigw.auth]
command = "/opt/tools/aigw"
args = ["token"]
refresh_interval_ms = 50000
`

// TestApply holds the cases of every program. A new program adds rows here.
func TestApply(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		client   setup.Client
		existing string
		plan     setup.Plan
		before   setup.Record
		// exact is the whole file. Empty checks want and gone instead.
		exact string
		want  []string
		gone  []string
	}{
		{name: "claude: a new file", client: setup.ClaudeCode{}, plan: plan, want: []string{
			`"apiKeyHelper": "/opt/tools/aigw token"`, `"ANTHROPIC_BASE_URL": "https://ai.example.com"`,
			`"CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1"`, `"CLAUDE_CODE_API_KEY_HELPER_TTL_MS": "50000"`,
			`"model": "gpt-6.2-sol"`, `"label": "GPT-6.2 Sol"`, `"description": "OpenAI's flagship."`, `"model": "glm-5.3"`,
		}, gone: []string{`"model": "claude-opus-5-5"`}},
		{name: "claude: other settings stay", client: setup.ClaudeCode{}, plan: plan,
			existing: `{"theme":"dark","env":{"EDITOR":"hx","ANTHROPIC_BASE_URL":"https://old.example.com"},"apiKeyHelper":"old"}`,
			want:     []string{`"theme": "dark"`, `"EDITOR": "hx"`, `"ANTHROPIC_BASE_URL": "https://ai.example.com"`}, gone: []string{"old"}},
		{name: "claude: a path with a space is quoted", client: setup.ClaudeCode{}, plan: setup.Plan{Gateway: "https://ai.example.com", Program: "/Users/Eva Example/bin/aigw"},
			want: []string{`"apiKeyHelper": "'/Users/Eva Example/bin/aigw' token"`}, gone: []string{"modelPicker"}},
		{name: "claude: a row of the same model is replaced and the person's stay", client: setup.ClaudeCode{}, plan: plan,
			existing: `{"modelPicker":{"replaceBuiltInOptions":true,"options":[{"model":"mine","label":"Mine"},{"model":"glm-5.3","label":"an old label"}]}}`,
			want:     []string{`"model": "mine"`, `"label": "GLM 5.3"`, `"replaceBuiltInOptions": true`}, gone: []string{"an old label"}},
		{name: "claude: a row of a model that is gone leaves", client: setup.ClaudeCode{}, plan: plan, before: setup.Record{Models: []string{"retired-1", "glm-5.3"}},
			existing: `{"modelPicker":{"options":[{"model":"mine"},{"model":"retired-1","label":"Retired"},{"model":"glm-5.3"}]}}`,
			want:     []string{`"model": "mine"`, `"model": "glm-5.3"`}, gone: []string{"retired-1"}},
		{name: "claude: without models the rows of the last run leave", client: setup.ClaudeCode{}, plan: setup.Plan{Gateway: plan.Gateway, Program: plan.Program},
			before: setup.Record{Models: []string{"glm-5.3"}}, existing: `{"modelPicker":{"options":[{"model":"mine"},{"model":"glm-5.3"}]}}`,
			want: []string{`"model": "mine"`}, gone: []string{"glm-5.3"}},

		{name: "codex: a new file", client: setup.Codex{}, plan: plan, exact: "model_provider = \"aigw\"\n\n" + codexTables},
		{name: "codex: the person's settings and comments stay", client: setup.Codex{}, plan: plan, existing: `# my setup
model = "gpt-6.2-sol"
model_provider = "openai" # was this

[tui]
theme = "dark"

[model_providers.other]
base_url = "https://other.example.com/v1"
`, exact: `# my setup
model = "gpt-6.2-sol"
model_provider = "aigw"

[tui]
theme = "dark"

[model_providers.other]
base_url = "https://other.example.com/v1"

` + codexTables},
		{name: "codex: an older entry is replaced, wherever it is", client: setup.Codex{}, plan: plan, existing: `model_provider = "aigw"

[model_providers.aigw]
base_url = "http://old.example.com/v1"
env_key = "OLD_KEY"

[model_providers.aigw.auth]
command = "old"

[projects."/work"]
trust_level = "trusted"
model_provider = "kept, because it is in a table"
`, exact: `model_provider = "aigw"

[projects."/work"]
trust_level = "trusted"
model_provider = "kept, because it is in a table"

` + codexTables},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			written, after, applyErr := tc.client.Apply([]byte(tc.existing), tc.plan, tc.before)
			if applyErr != nil {
				t.Fatal(applyErr.Display())
			}

			if tc.exact != "" && string(written) != tc.exact {
				t.Errorf("got\n%s\nwant\n%s", written, tc.exact)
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

			if again, _, _ := tc.client.Apply(written, tc.plan, after); string(again) != string(written) {
				t.Errorf("a second run changed the file:\n%s", again)
			}
		})
	}

	if _, _, applyErr := (setup.ClaudeCode{}).Apply([]byte("{broken"), plan, setup.Record{}); applyErr == nil {
		t.Error("a broken file was overwritten")
	}
}

// TestRemove checks for every program that Remove undoes Apply and leaves
// what the person wrote.
func TestRemove(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		client setup.Client
		// own is the person's file before the gateway came.
		own string
		// edit changes the file after Apply, as a person might.
		edit func(string) string
		want []string
		gone []string
	}{
		{name: "claude: back to the person's file", client: setup.ClaudeCode{},
			own: "{\n  \"env\": {\n    \"EDITOR\": \"hx\"\n  },\n  \"modelPicker\": {\n    \"options\": [\n      {\n        \"model\": \"mine\"\n      }\n    ]\n  },\n  \"theme\": \"dark\"\n}\n"},
		{name: "claude: nothing of the person's, nothing left", client: setup.ClaudeCode{}, own: "", want: []string{"{}"}},
		{name: "claude: a value the person changed afterwards stays", client: setup.ClaudeCode{}, own: "",
			edit: func(file string) string {
				return strings.Replace(file, "https://ai.example.com", "https://mine.example.com", 1)
			},
			want: []string{`"ANTHROPIC_BASE_URL": "https://mine.example.com"`}, gone: []string{"apiKeyHelper", "gpt-6.2-sol"}},
		{name: "codex: back to the person's file", client: setup.Codex{}, own: "# my setup\nmodel = \"gpt-6.2-sol\"\n\n[tui]\ntheme = \"dark\"\n"},
		{name: "codex: nothing of the person's, nothing left", client: setup.Codex{}, own: ""},
		{name: "codex: another provider the person chose afterwards stays", client: setup.Codex{}, own: "",
			edit: func(file string) string {
				return strings.Replace(file, `model_provider = "aigw"`, `model_provider = "other"`, 1)
			},
			want: []string{`model_provider = "other"`}, gone: []string{"model_providers.aigw"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			applied, record, applyErr := tc.client.Apply([]byte(tc.own), plan, setup.Record{})
			if applyErr != nil {
				t.Fatal(applyErr.Display())
			}

			file := string(applied)
			if tc.edit != nil {
				file = tc.edit(file)
			}

			removed, removeErr := tc.client.Remove([]byte(file), record)
			if removeErr != nil {
				t.Fatal(removeErr.Display())
			}

			if tc.edit == nil && len(tc.want) == 0 && string(removed) != tc.own {
				t.Errorf("got\n%s\nwant the file as it was\n%s", removed, tc.own)
			}

			for _, want := range tc.want {
				if !strings.Contains(string(removed), want) {
					t.Errorf("no %s in\n%s", want, removed)
				}
			}

			for _, gone := range tc.gone {
				if strings.Contains(string(removed), gone) {
					t.Errorf("%s is still in\n%s", gone, removed)
				}
			}
		})
	}
}

// TestMachine checks the part every program shares: paths, the dry run, the
// copy of the file as it was, the mode, and the Records.
func TestMachine(t *testing.T) {
	t.Parallel()

	for _, client := range setup.Clients() {
		t.Run(client.Name(), func(t *testing.T) {
			t.Parallel()

			home := t.TempDir()
			machine := setup.Machine{Home: home, Lookup: func(string) (string, bool) { return "", false }, State: filepath.Join(home, "state", "setup.json")}
			path := client.Path(home, machine.Lookup)

			if !strings.HasPrefix(path, home) {
				t.Fatalf("the path %s is outside of the home directory", path)
			}

			dry, dryErr := machine.Update(client, plan, true)
			if _, statErr := os.Stat(path); dryErr != nil || !dry.Changed || dry.Content == "" || statErr == nil {
				t.Fatalf("a dry run = %+v, %v, file exists: %t", dry, dryErr, statErr == nil)
			}

			first, firstErr := machine.Update(client, plan, false)
			if firstErr != nil || !first.Changed || first.Backup != "" {
				t.Fatalf("the first run = %+v, %v", first, firstErr)
			}

			if second, secondErr := machine.Update(client, plan, false); secondErr != nil || second.Changed {
				t.Errorf("the second run = %+v, %v", second, secondErr)
			}

			moved := setup.Plan{Gateway: "https://other.example.com", Program: plan.Program}
			third, thirdErr := machine.Update(client, moved, false)

			kept, _ := os.ReadFile(third.Backup)
			now, _ := os.ReadFile(path)

			if thirdErr != nil || !third.Changed || !strings.Contains(string(kept), "ai.example.com") || !strings.Contains(string(now), "other.example.com") {
				t.Errorf("a changed plan = %+v, %v", third, thirdErr)
			}

			// The second plan has no models, so the rows of the first are gone.
			if strings.Contains(string(now), "gpt-6.2-sol") {
				t.Errorf("an entry of the first run is still in\n%s", now)
			}

			if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
				t.Errorf("%s has the mode %v", path, info.Mode().Perm())
			}

			removed, removeErr := machine.Remove(client, false)
			if removeErr != nil || !removed.Changed || strings.Contains(removed.Content, "other.example.com") {
				t.Errorf("remove = %+v, %v", removed, removeErr)
			}

			if _, statErr := os.Stat(machine.State); statErr == nil {
				t.Error("the Records are still there after the last file was cleaned")
			}
		})
	}
}

func TestPaths(t *testing.T) {
	t.Parallel()

	moved := func(name string) (string, bool) { return "/moved/" + name, true }
	stays := func(string) (string, bool) { return "", false }

	cases := []struct {
		client setup.Client
		lookup setup.Lookup
		want   string
	}{
		{client: setup.ClaudeCode{}, lookup: stays, want: "/home/eva/.claude/settings.json"},
		{client: setup.ClaudeCode{}, lookup: moved, want: "/moved/CLAUDE_CONFIG_DIR/settings.json"},
		{client: setup.Codex{}, lookup: stays, want: "/home/eva/.codex/config.toml"},
		{client: setup.Codex{}, lookup: moved, want: "/moved/CODEX_HOME/config.toml"},
	}

	for _, tc := range cases {
		if got := tc.client.Path("/home/eva", tc.lookup); got != tc.want {
			t.Errorf("%s: Path() = %s, want %s", tc.client.Name(), got, tc.want)
		}
	}
}

func TestRegistry(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}

	for _, client := range setup.Clients() {
		if client.Name() == "" || client.Title() == "" || seen[client.Name()] {
			t.Errorf("the client %q (%q) has no name, no title, or is listed twice", client.Name(), client.Title())
		}

		seen[client.Name()] = true

		if found, known := setup.Find(client.Name()); !known || found.Name() != client.Name() {
			t.Errorf("Find(%q) = %v, %t", client.Name(), found, known)
		}
	}

	if _, known := setup.Find("emacs"); known {
		t.Error("Find knows a program that isn't listed")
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
