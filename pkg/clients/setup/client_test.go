package setup_test

import (
	"slices"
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

	bare = setup.Plan{Gateway: plan.Gateway, Program: plan.Program}

	nothing = func(string) (string, bool) { return "", false }
)

const (
	codexTables = `[model_providers.aigw]
name = "AI gateway"
base_url = "https://ai.example.com/v1"
wire_api = "responses"
supports_standalone_web_search = true

[model_providers.aigw.auth]
command = "/opt/tools/aigw"
args = ["token"]
refresh_interval_ms = 50000
`

	// claudeOwn is a file as a person keeps it: four spaces, their own
	// order, an array in one line, a command with `&&`, a large number.
	claudeOwn = `{
    "theme": "dark",
    "permissions": {"allow": ["Bash(ls && pwd)", "Read"]},
    "env": {
        "EDITOR": "hx"
    },
    "big": 12345678901234567890
}
`

	claudeOwnApplied = `{
    "theme": "dark",
    "permissions": {"allow": ["Bash(ls && pwd)", "Read"]},
    "env": {
        "EDITOR": "hx",
        "ANTHROPIC_BASE_URL": "https://ai.example.com",
        "CLAUDE_CODE_API_KEY_HELPER_TTL_MS": "50000",
        "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1"
    },
    "big": 12345678901234567890,
    "apiKeyHelper": "/opt/tools/aigw token"
}
`

	claudeNew = `{
  "apiKeyHelper": "/opt/tools/aigw token",
  "env": {
    "ANTHROPIC_BASE_URL": "https://ai.example.com",
    "CLAUDE_CODE_API_KEY_HELPER_TTL_MS": "50000",
    "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1"
  },
  "modelPicker": {
    "options": [
      {
        "model": "gpt-6.2-sol",
        "label": "GPT-6.2 Sol",
        "description": "OpenAI's flagship."
      },
      {
        "model": "glm-5.3",
        "label": "GLM 5.3"
      }
    ]
  }
}
`

	// codexOwn has what trips an editor that looks at single lines: an
	// array over several lines with a row that looks like a table, and a
	// string over several lines with a line that looks like a setting.
	codexOwn = `# my setup
model = "gpt-6.2-sol"
model_provider = "openai" # was this
notify = [
  ["say", "done"],
]
instructions = """
model_provider = "not a setting"
[model_providers.aigw]
"""

# tables
[tui]
theme = "dark"

[model_providers.other]
base_url = "https://other.example.com/v1"
`
)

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
		{name: "claude: a new file", client: setup.ClaudeCode{}, plan: plan, exact: claudeNew},
		{name: "claude: the person's file stays byte for byte around the entries", client: setup.ClaudeCode{}, plan: bare, existing: claudeOwn, exact: claudeOwnApplied},
		{name: "claude: Windows line ends and a byte order mark stay", client: setup.ClaudeCode{}, plan: bare,
			existing: "\xef\xbb\xbf" + strings.ReplaceAll(claudeOwn, "\n", "\r\n"), exact: "\xef\xbb\xbf" + strings.ReplaceAll(claudeOwnApplied, "\n", "\r\n")},
		{name: "claude: a file in one line stays in one line", client: setup.ClaudeCode{}, plan: bare,
			existing: `{"theme":"dark","env":{"EDITOR":"hx","ANTHROPIC_BASE_URL":"https://old.example.com"},"apiKeyHelper":"old"}`,
			exact:    `{"theme":"dark","env":{"EDITOR":"hx","ANTHROPIC_BASE_URL":"https://ai.example.com", "CLAUDE_CODE_API_KEY_HELPER_TTL_MS": "50000", "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1"},"apiKeyHelper":"/opt/tools/aigw token"}`},
		{name: "claude: a path with a space is quoted", client: setup.ClaudeCode{}, plan: setup.Plan{Gateway: "https://ai.example.com", Program: "/Users/Eva Example/bin/aigw"},
			want: []string{`"apiKeyHelper": "'/Users/Eva Example/bin/aigw' token"`}, gone: []string{"modelPicker"}},
		{name: "claude: a row of the same model gets the label and keeps its place, and the person's stay", client: setup.ClaudeCode{}, plan: plan,
			existing: `{"modelPicker":{"replaceBuiltInOptions":true,"options":[{"model":"glm-5.3","label":"an old label","behavesAs":"sonnet"},{"model":"mine","label":"Mine"}]}}`,
			want:     []string{`{"model":"glm-5.3","label":"GLM 5.3","behavesAs":"sonnet"},{"model":"mine","label":"Mine"}, {"model":"gpt-6.2-sol"`, `"replaceBuiltInOptions":true`}, gone: []string{"an old label"}},
		{name: "claude: a row of a model that is gone leaves", client: setup.ClaudeCode{}, plan: plan, before: setup.Record{Models: []string{"retired-1", "glm-5.3"}},
			existing: `{"modelPicker":{"options":[{"model":"mine"},{"model":"retired-1","label":"Retired"},{"model":"glm-5.3"}]}}`,
			want:     []string{`{"model":"mine"},{"model":"glm-5.3", "label": "GLM 5.3"}`}, gone: []string{"retired-1"}},
		{name: "claude: without models the rows of the last run leave", client: setup.ClaudeCode{}, plan: bare,
			before: setup.Record{Models: []string{"glm-5.3"}}, existing: `{"modelPicker":{"options":[{"model":"mine"},{"model":"glm-5.3"}]}}`,
			want: []string{`"options":[{"model":"mine"}]`}, gone: []string{"glm-5.3"}},
		{name: "claude: the last row of the last run takes the picker with it", client: setup.ClaudeCode{}, plan: bare,
			before: setup.Record{Models: []string{"glm-5.3"}}, existing: "{\n  \"modelPicker\": {\n    \"options\": [\n      {\n        \"model\": \"glm-5.3\"\n      }\n    ]\n  }\n}\n",
			gone: []string{"modelPicker"}},

		{name: "codex: a new file", client: setup.Codex{}, plan: plan, exact: "model_provider = \"aigw\"\n\n" + codexTables},
		{name: "codex: the person's settings, comments and order stay", client: setup.Codex{}, plan: plan, existing: codexOwn,
			exact: strings.Replace(codexOwn, `"openai" # was this`, `"aigw" # was this`, 1) + "\n" + codexTables},
		{name: "codex: Windows line ends stay", client: setup.Codex{}, plan: plan, existing: strings.ReplaceAll(codexOwn, "\n", "\r\n"),
			exact: strings.ReplaceAll(strings.Replace(codexOwn, `"openai" # was this`, `"aigw" # was this`, 1)+"\n"+codexTables, "\n", "\r\n")},
		{name: "codex: a file that starts with a table gets the selection above it", client: setup.Codex{}, plan: plan, existing: "# mine\n\n[tui]\ntheme = \"dark\"\n",
			exact: "# mine\nmodel_provider = \"aigw\"\n\n[tui]\ntheme = \"dark\"\n\n" + codexTables},
		{name: "codex: an older entry is corrected where it stands, and what the person added to it stays", client: setup.Codex{}, plan: plan, existing: `model_provider = "aigw"

[model_providers.aigw]
base_url = "http://old.example.com/v1" # the gateway
env_key = "OLD_KEY"
request_max_retries = 4

[model_providers.aigw.auth]
command = "old"

[projects."/work"]
trust_level = "trusted"
model_provider = "kept, because it is in a table"
`, exact: `model_provider = "aigw"

[model_providers.aigw]
base_url = "https://ai.example.com/v1" # the gateway
request_max_retries = 4
name = "AI gateway"
wire_api = "responses"
supports_standalone_web_search = true

[model_providers.aigw.auth]
command = "/opt/tools/aigw"
args = ["token"]
refresh_interval_ms = 50000

[projects."/work"]
trust_level = "trusted"
model_provider = "kept, because it is in a table"
`},
		{name: "codex: the table for sign-in goes below the gateway's table", client: setup.Codex{}, plan: plan,
			existing: "[model_providers.aigw]\nname = \"AI gateway\"\n\n[tui]\ntheme = \"dark\"\n",
			want:     []string{"wire_api = \"responses\"\nsupports_standalone_web_search = true\n\n[model_providers.aigw.auth]\ncommand = \"/opt/tools/aigw\"\nargs = [\"token\"]\nrefresh_interval_ms = 50000\n\n[tui]"}},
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
}

// TestApplyRefuses holds the files no program may write over.
func TestApplyRefuses(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		client   setup.Client
		existing string
		problem  string
	}{
		{name: "claude: broken JSON", client: setup.ClaudeCode{}, existing: "{broken", problem: "isn't valid JSON"},
		{name: "claude: a comment, which Claude Code refuses too", client: setup.ClaudeCode{}, existing: "{\n  // mine\n}", problem: "isn't valid JSON"},
		{name: "claude: a list", client: setup.ClaudeCode{}, existing: "[]", problem: "doesn't hold a JSON object"},
		{name: "codex: broken TOML", client: setup.Codex{}, existing: "model = \n", problem: "isn't valid TOML"},
		{name: "codex: the gateway as an inline table", client: setup.Codex{}, existing: "[model_providers]\naigw = { base_url = \"https://old.example.com/v1\" }\n", problem: "doesn't fit"},
		{name: "codex: the gateway with dotted keys", client: setup.Codex{}, existing: "model_providers.aigw.auth.command = \"old\"\n\n[tui]\ntheme = \"dark\"\n", problem: "doesn't fit"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			written, _, applyErr := tc.client.Apply([]byte(tc.existing), plan, setup.Record{})
			if applyErr == nil || written != nil || !strings.Contains(applyErr.Display(), tc.problem) || len(applyErr.Advice()) == 0 {
				t.Errorf("Apply() = %q, %v, want an error with advice about %q", written, applyErr, tc.problem)
			}
		})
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
		// lost runs Remove without the Record.
		lost bool
		// exact is the whole file after Remove. Without it and without
		// want, the file has to be the person's again.
		exact string
		want  []string
		gone  []string
	}{
		{name: "claude: back to the person's file", client: setup.ClaudeCode{}, own: claudeOwn},
		{name: "claude: back to the person's file with a model picker", client: setup.ClaudeCode{},
			own: "{\n  \"env\": {\n    \"EDITOR\": \"hx\"\n  },\n  \"modelPicker\": {\n    \"options\": [\n      {\n        \"model\": \"mine\"\n      }\n    ]\n  },\n  \"theme\": \"dark\"\n}\n"},
		{name: "claude: what the gateway replaced comes back", client: setup.ClaudeCode{},
			own: "{\n  \"apiKeyHelper\": \"~/bin/other-helper\",\n  \"env\": {\n    \"ANTHROPIC_BASE_URL\": \"https://other.example.com\"\n  }\n}\n"},
		// The key comes back as the last of `env`: its old place is not kept.
		{name: "claude: the key of another gateway comes back", client: setup.ClaudeCode{},
			own:   "{\n  \"env\": {\n    \"ANTHROPIC_AUTH_TOKEN\": \"sk-old\",\n    \"ANTHROPIC_BASE_URL\": \"https://litellm.example.com\"\n  }\n}\n",
			exact: "{\n  \"env\": {\n    \"ANTHROPIC_BASE_URL\": \"https://litellm.example.com\",\n    \"ANTHROPIC_AUTH_TOKEN\": \"sk-old\"\n  }\n}\n"},
		{name: "claude: nothing of the person's, nothing left", client: setup.ClaudeCode{}, own: "", exact: "{}\n"},
		{name: "claude: a value the person changed afterwards stays", client: setup.ClaudeCode{}, own: "",
			edit: func(file string) string {
				return strings.Replace(file, "https://ai.example.com", "https://mine.example.com", 1)
			},
			want: []string{`"ANTHROPIC_BASE_URL": "https://mine.example.com"`}, gone: []string{"apiKeyHelper", "gpt-6.2-sol"}},
		{name: "claude: without the Record the helper and its settings still leave", client: setup.ClaudeCode{}, own: "{\n  \"theme\": \"dark\"\n}\n", lost: true,
			want: []string{`"theme": "dark"`}, gone: []string{"apiKeyHelper", "ANTHROPIC_BASE_URL", "env"}},
		{name: "codex: back to the person's file", client: setup.Codex{}, own: codexOwn},
		{name: "codex: back to the person's file with Windows line ends", client: setup.Codex{}, own: strings.ReplaceAll(codexOwn, "\n", "\r\n")},
		{name: "codex: nothing of the person's, nothing left", client: setup.Codex{}, own: ""},
		{name: "codex: another provider the person chose afterwards stays", client: setup.Codex{}, own: "",
			edit: func(file string) string {
				return strings.Replace(file, `model_provider = "aigw"`, `model_provider = "other"`, 1)
			},
			exact: "model_provider = \"other\"\n"},
		{name: "codex: without the Record the tables and the selection still leave", client: setup.Codex{}, own: codexOwn, lost: true,
			exact: strings.Replace(codexOwn, "model_provider = \"openai\" # was this\n", "", 1)},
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

			if tc.lost {
				record = setup.Record{}
			}

			removed, removeErr := tc.client.Remove([]byte(file), record)
			if removeErr != nil {
				t.Fatal(removeErr.Display())
			}

			exact := tc.exact
			if exact == "" && len(tc.want) == 0 {
				exact = tc.own
			}

			if len(tc.want) == 0 && string(removed) != exact {
				t.Errorf("got\n%s\nwant\n%s", removed, exact)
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

// TestEveryClient holds every listed program to the contract of Client. It
// knows no program by name, so a new one is checked without a new test.
func TestEveryClient(t *testing.T) {
	t.Parallel()

	for _, client := range setup.Clients() {
		t.Run(client.Name(), func(t *testing.T) {
			t.Parallel()

			first, record, applyErr := client.Apply(nil, plan, setup.Record{})
			if applyErr != nil || len(first) == 0 {
				t.Fatalf("Apply(nothing) = %q, %v", first, applyErr)
			}

			// A program either runs `aigw token`, or reads the token from
			// the variable `aigw run` sets. Nothing else renews a token.
			names := plan.Program
			if starter, starts := client.(setup.Starter); starts {
				names = ""

				if len(starter.Variables()) == 0 || starter.Variables()[0] != setup.TokenVariable || starter.Binary() == "" {
					t.Errorf("Variables() = %q, Binary() = %q", starter.Variables(), starter.Binary())
				}
			}

			if !strings.Contains(string(first), "ai.example.com") || !strings.Contains(string(first), names) {
				t.Errorf("the file names neither the gateway nor the program:\n%s", first)
			}

			if again, same, _ := client.Apply(first, plan, record); string(again) != string(first) || len(same.Replaced) != 0 {
				t.Errorf("a second Apply changed the file, or says it replaced something: %+v\n%s", same, again)
			}

			windows := strings.ReplaceAll(string(first), "\n", "\r\n")
			if kept, _, _ := client.Apply([]byte(windows), plan, record); string(kept) != windows {
				t.Errorf("Apply changed a file with Windows line ends:\n%q", kept)
			}

			moved := setup.Plan{Gateway: "https://other.example.com", Program: "/elsewhere/aigw"}

			second, later, moveErr := client.Apply(first, moved, record)
			if moveErr != nil || strings.Contains(string(second), "ai.example.com") || strings.Contains(string(second), plan.Program) || len(later.Replaced) != 0 {
				t.Errorf("Apply with another gateway = %+v, %v\n%s", later, moveErr, second)
			}

			for name, removes := range map[string]setup.Record{"with the Record": later, "without the Record": {}} {
				removed, removeErr := client.Remove(second, removes)
				if removeErr != nil || strings.Contains(string(removed), "example.com") || strings.Contains(string(removed), "aigw") {
					t.Errorf("Remove %s left the gateway in the file: %v\n%s", name, removeErr, removed)
				}
			}

			if gone, removeErr := client.Remove(nil, setup.Record{}); removeErr != nil || strings.Contains(string(gone), "aigw") {
				t.Errorf("Remove(nothing) = %q, %v", gone, removeErr)
			}

			if written, _, brokenErr := client.Apply([]byte("\x00{[=\n"), plan, setup.Record{}); brokenErr == nil || written != nil || len(brokenErr.Advice()) == 0 {
				t.Errorf("Apply(a broken file) = %q, %v, want an error with advice", written, brokenErr)
			}

			for _, finding := range client.Check(first, plan, nothing) {
				if finding.Severity != setup.Problem && finding.Severity != setup.Note {
					t.Errorf("the finding %q has the unknown severity %q", finding.Text, finding.Severity)
				}

				if !strings.HasSuffix(finding.Text, ".") || !strings.Contains(finding.Text, ". ") {
					t.Errorf("the finding %q doesn't say what to do", finding.Text)
				}
			}
		})
	}
}

func TestCheck(t *testing.T) {
	t.Parallel()

	shell := func(names ...string) setup.Lookup {
		return func(name string) (string, bool) {
			if slices.Contains(names, name) {
				return "x", true
			}

			return "", false
		}
	}

	cases := []struct {
		name    string
		client  setup.Client
		written string
		plan    setup.Plan
		lookup  setup.Lookup
		want    []string
		// severity is what every finding of the case has.
		severity setup.Severity
	}{
		{name: "claude: nothing in the way", client: setup.ClaudeCode{}, written: claudeNew, plan: plan, lookup: nothing},
		{name: "claude: a key in the shell", client: setup.ClaudeCode{}, written: claudeNew, plan: plan, lookup: shell("ANTHROPIC_API_KEY"), want: []string{"ANTHROPIC_API_KEY is set in this shell"}, severity: setup.Problem},
		{name: "claude: a token and a cloud in the shell", client: setup.ClaudeCode{}, plan: plan, lookup: shell("ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK"),
			written: claudeNew, want: []string{"ANTHROPIC_AUTH_TOKEN is set in this shell", "CLAUDE_CODE_USE_BEDROCK is set in this shell"}, severity: setup.Problem},
		{name: "codex: HTTPS", client: setup.Codex{}, plan: plan, lookup: nothing},
		{name: "codex: a profile of another gateway", client: setup.Codex{}, plan: plan, lookup: nothing, severity: setup.Problem,
			written: "profile = \"old\"\nmodel_provider = \"aigw\"\n\n[profiles.old]\nmodel_provider = \"litellm\"\n", want: []string{`the profile "old", which names the provider "litellm"`}},
		{name: "codex: a profile that names no provider", client: setup.Codex{}, plan: plan, lookup: nothing,
			written: "profile = \"fast\"\n\n[profiles.fast]\nmodel = \"gpt-6-luna\"\n"},
		{name: "claude: the address of another gateway in the shell", client: setup.ClaudeCode{}, written: claudeNew, plan: plan, severity: setup.Note,
			lookup: func(name string) (string, bool) { return "https://litellm.example.com", name == "ANTHROPIC_BASE_URL" }, want: []string{"ANTHROPIC_BASE_URL is set in this shell to https://litellm.example.com"}},
		{name: "claude: the address of this gateway in the shell", client: setup.ClaudeCode{}, written: claudeNew, plan: plan,
			lookup: func(name string) (string, bool) { return plan.Gateway + "/", name == "ANTHROPIC_BASE_URL" }},
		{name: "codex: no HTTPS", client: setup.Codex{}, plan: setup.Plan{Gateway: "http://localhost:8080"}, lookup: nothing, want: []string{"only over HTTPS"}, severity: setup.Note},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			findings := tc.client.Check([]byte(tc.written), tc.plan, tc.lookup)
			if len(findings) != len(tc.want) {
				t.Fatalf("Check() = %q, want %d findings", findings, len(tc.want))
			}

			for position, want := range tc.want {
				if !strings.Contains(findings[position].Text, want) || findings[position].Severity != tc.severity {
					t.Errorf("finding %d = %+v, want a %s that contains %q", position, findings[position], tc.severity, want)
				}
			}
		})
	}
}

func TestPaths(t *testing.T) {
	t.Parallel()

	moved := func(name string) (string, bool) { return "/moved/" + name, true }

	cases := []struct {
		client setup.Client
		lookup setup.Lookup
		want   string
	}{
		{client: setup.ClaudeCode{}, lookup: nothing, want: "/home/eva/.claude/settings.json"},
		{client: setup.ClaudeCode{}, lookup: moved, want: "/moved/CLAUDE_CONFIG_DIR/settings.json"},
		{client: setup.Codex{}, lookup: nothing, want: "/home/eva/.codex/config.toml"},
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

	for name, want := range map[string]bool{"claude-opus-5-5": true, "eu.Anthropic.x": true, "gpt-6.2-sol": false, "made-up": false} {
		if got := setup.Found(name); got != want {
			t.Errorf("Found(%q) = %t", name, got)
		}
	}
}

func TestDiff(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		before string
		after  string
		want   string
	}{
		{name: "the same", before: "a\nb\n", after: "a\nb\n", want: ""},
		{name: "a new file", before: "", after: "a\nb\n", want: "+ a\n+ b"},
		{name: "a file that empties", before: "a\n", after: "", want: "- a"},
		{name: "a line changes far from the others", before: "1\n2\n3\n4\n5\n6\n7\n8\n", after: "1\n2\n3\n4\n5\n6\nseven\n8\n", want: "  ...\n  5\n  6\n- 7\n+ seven\n  8"},
		{name: "two places", before: "1\n2\n3\n4\n5\n6\n7\n8\n9\n", after: "one\n2\n3\n4\n5\n6\n7\n8\n9\n10\n", want: "- 1\n+ one\n  2\n  3\n  ...\n  8\n  9\n+ 10"},
		{name: "line ends alone are no change of a line", before: "a\r\nb\r\n", after: "a\r\nb\r\nc\r\n", want: "  a\n  b\n+ c"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := setup.Diff(tc.before, tc.after); got != tc.want {
				t.Errorf("Diff() =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}
