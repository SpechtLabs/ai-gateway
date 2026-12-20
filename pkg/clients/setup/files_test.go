package setup_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
)

// meddling is a program that writes its own file while `aigw setup` edits
// it, as Claude Code does when a person changes a setting.
type meddling struct {
	setup.ClaudeCode

	path  string
	times int
	seen  *int
}

func (client meddling) Path(string, setup.Lookup) string { return client.path }

func (client meddling) Apply(existing []byte, plan setup.Plan, before setup.Record) ([]byte, setup.Record, humane.Error) {
	*client.seen++
	if *client.seen <= client.times {
		_ = os.WriteFile(client.path, []byte(`{"theme": "run `+strings.Repeat("i", *client.seen)+`"}`+"\n"), 0o600)
	}

	return client.ClaudeCode.Apply(existing, plan, before)
}

func machineIn(home string) setup.Machine {
	return setup.Machine{Home: home, Lookup: func(string) (string, bool) { return "", false }, State: filepath.Join(home, "state", "setup.json")}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()

	content, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}

	return string(content)
}

func mustWrite(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()

	if mkdirErr := os.MkdirAll(filepath.Dir(path), 0o700); mkdirErr != nil {
		t.Fatal(mkdirErr)
	}

	if writeErr := os.WriteFile(path, []byte(content), mode); writeErr != nil {
		t.Fatal(writeErr)
	}
}

// TestMachine checks the part every program shares, for every program:
// paths, the dry run, the copy of the file as it was, the Records, and that
// Remove leaves no trace.
func TestMachine(t *testing.T) {
	t.Parallel()

	for _, client := range setup.Clients() {
		t.Run(client.Name(), func(t *testing.T) {
			t.Parallel()

			home := t.TempDir()
			machine := machineIn(home)
			path := client.Path(home, machine.Lookup)

			if !strings.HasPrefix(path, home) {
				t.Fatalf("the path %s is outside of the home directory", path)
			}

			if machine.Installed(client) || machine.Known(client) {
				t.Error("a program without a directory counts as installed or set up")
			}

			dry, dryErr := machine.Update(t.Context(), client, plan, true)
			if _, statErr := os.Stat(path); dryErr != nil || !dry.Changed || dry.Content == "" || dry.Diff() == "" || statErr == nil {
				t.Fatalf("a dry run = %+v, %v, file exists: %t", dry, dryErr, statErr == nil)
			}

			first, firstErr := machine.Update(t.Context(), client, plan, false)
			if firstErr != nil || !first.Changed || first.Backup != "" || !machine.Known(client) || !machine.Installed(client) {
				t.Fatalf("the first run = %+v, %v", first, firstErr)
			}

			if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
				t.Errorf("the new file %s has the mode %v", path, info.Mode().Perm())
			}

			if second, secondErr := machine.Update(t.Context(), client, plan, false); secondErr != nil || second.Changed || second.Diff() != "" {
				t.Errorf("the second run = %+v, %v", second, secondErr)
			}

			moved := setup.Plan{Gateway: "https://other.example.com", Program: plan.Program}
			third, thirdErr := machine.Update(t.Context(), client, moved, false)

			if thirdErr != nil || !third.Changed || !strings.Contains(mustRead(t, third.Backup), "ai.example.com") || !strings.Contains(mustRead(t, path), "other.example.com") {
				t.Errorf("a changed plan = %+v, %v", third, thirdErr)
			}

			// The second plan has no models, so the rows of the first are gone.
			if strings.Contains(mustRead(t, path), "gpt-6.2-sol") {
				t.Errorf("an entry of the first run is still in\n%s", mustRead(t, path))
			}

			removed, removeErr := machine.Remove(t.Context(), client, false)
			if removeErr != nil || !removed.Changed || !removed.Removed {
				t.Errorf("remove = %+v, %v", removed, removeErr)
			}

			if _, statErr := os.Stat(path); statErr == nil {
				t.Error("the file that setup created is still there after remove")
			}

			if _, statErr := os.Stat(machine.State); statErr == nil || machine.Known(client) {
				t.Error("the Records are still there after the last file was cleaned")
			}

			if leftover, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".*aigw-*")); len(leftover) > 0 {
				t.Errorf("temporary files stayed: %v", leftover)
			}
		})
	}
}

// TestFiles checks what Machine does with the files people really have.
func TestFiles(t *testing.T) {
	t.Parallel()

	const own = "{\n  \"theme\": \"dark\"\n}\n"

	cases := []struct {
		name string
		// prepare makes the file and returns its path and the file that
		// should be written, if that is another one.
		prepare func(t *testing.T, home string) (path, target string)
		mode    os.FileMode
		fails   string
	}{
		{name: "a file keeps its mode", mode: 0o644, prepare: func(t *testing.T, home string) (string, string) {
			path := filepath.Join(home, ".claude", "settings.json")
			mustWrite(t, path, own, 0o644)

			return path, path
		}},
		{name: "a link stays a link, and its file is written", mode: 0o640, prepare: func(t *testing.T, home string) (string, string) {
			path, target := filepath.Join(home, ".claude", "settings.json"), filepath.Join(home, "dotfiles", "settings.json")
			mustWrite(t, target, own, 0o640)

			if mkdirErr := os.MkdirAll(filepath.Dir(path), 0o700); mkdirErr != nil {
				t.Fatal(mkdirErr)
			}

			if linkErr := os.Symlink(filepath.Join("..", "dotfiles", "settings.json"), path); linkErr != nil {
				t.Fatal(linkErr)
			}

			return path, target
		}},
		{name: "a read-only file is left alone", fails: "read-only", prepare: func(t *testing.T, home string) (string, string) {
			path := filepath.Join(home, ".claude", "settings.json")
			mustWrite(t, path, own, 0o444)

			return path, path
		}},
		{name: "a link to nothing is left alone", fails: "link to a file that doesn't exist", prepare: func(t *testing.T, home string) (string, string) {
			path := filepath.Join(home, ".claude", "settings.json")
			if mkdirErr := os.MkdirAll(filepath.Dir(path), 0o700); mkdirErr != nil {
				t.Fatal(mkdirErr)
			}

			if linkErr := os.Symlink(filepath.Join(home, "nowhere.json"), path); linkErr != nil {
				t.Fatal(linkErr)
			}

			return path, path
		}},
		{name: "a broken file is left alone", fails: "isn't valid JSON", prepare: func(t *testing.T, home string) (string, string) {
			path := filepath.Join(home, ".claude", "settings.json")
			mustWrite(t, path, "{broken", 0o600)

			return path, path
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			home := t.TempDir()
			machine := machineIn(home)
			path, target := tc.prepare(t, home)
			before, _ := os.ReadFile(target)

			result, updateErr := machine.Update(t.Context(), setup.ClaudeCode{}, plan, false)

			if tc.fails != "" {
				if updateErr == nil || !strings.Contains(updateErr.Display(), tc.fails) || len(updateErr.Advice()) == 0 {
					t.Fatalf("Update() = %+v, %v, want an error with advice about %q", result, updateErr, tc.fails)
				}

				if after, _ := os.ReadFile(target); string(after) != string(before) {
					t.Errorf("the file changed although the run failed:\n%s", after)
				}

				return
			}

			if updateErr != nil {
				t.Fatal(updateErr.Display())
			}

			if info, _ := os.Stat(target); info.Mode().Perm() != tc.mode {
				t.Errorf("the mode is %v, want %v", info.Mode().Perm(), tc.mode)
			}

			if link, _ := os.Lstat(path); path != target && link.Mode()&os.ModeSymlink == 0 {
				t.Error("the link was replaced by a file")
			}

			if path != target && result.Target == "" {
				t.Error("the result doesn't name the file behind the link")
			}

			if written := mustRead(t, target); !strings.HasPrefix(written, "{\n  \"theme\": \"dark\",\n  \"apiKeyHelper\"") {
				t.Errorf("the file was not edited in place:\n%s", written)
			}

			if kept := mustRead(t, result.Backup); kept != own || result.Backup != path+".bak" {
				t.Errorf("the copy %s holds\n%s", result.Backup, kept)
			}

			// The person's file was there before, so Remove keeps it.
			removed, removeErr := machine.Remove(t.Context(), setup.ClaudeCode{}, false)
			if removeErr != nil || removed.Removed || mustRead(t, target) != own {
				t.Errorf("remove = %+v, %v, the file holds\n%s", removed, removeErr, mustRead(t, target))
			}
		})
	}
}

// TestChangedMeanwhile checks that what the program wrote between the
// reading and the writing isn't lost, and that the run gives up when the
// program never stops.
func TestChangedMeanwhile(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		times int
		want  string
		fails bool
	}{
		{name: "one change is taken in", times: 1, want: `"theme": "run i"`},
		{name: "two changes are taken in", times: 2, want: `"theme": "run ii"`},
		{name: "a file that never rests is left alone", times: 9, fails: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			home := t.TempDir()
			seen := 0
			client := meddling{path: filepath.Join(home, "settings.json"), times: tc.times, seen: &seen}

			_, updateErr := machineIn(home).Update(t.Context(), client, plan, false)
			if (updateErr != nil) != tc.fails {
				t.Fatalf("Update() = %v, fails = %t", updateErr, tc.fails)
			}

			written := mustRead(t, client.path)
			if tc.fails {
				if strings.Contains(written, "apiKeyHelper") {
					t.Errorf("the run gave up and wrote anyway:\n%s", written)
				}

				return
			}

			if !strings.Contains(written, tc.want) || !strings.Contains(written, "apiKeyHelper") {
				t.Errorf("the file holds\n%s", written)
			}
		})
	}
}

// TestConcurrentRuns starts many runs at once. The lock lets one after the
// other through, so the file is whole and every run saw the one before.
func TestConcurrentRuns(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	machine := machineIn(home)
	path := setup.ClaudeCode{}.Path(home, machine.Lookup)

	mustWrite(t, path, "{\n  \"theme\": \"dark\"\n}\n", 0o600)

	var group sync.WaitGroup

	for range 8 {
		group.Go(func() {
			if _, updateErr := machine.Update(t.Context(), setup.ClaudeCode{}, plan, false); updateErr != nil {
				t.Error(updateErr.Display())
			}
		})
	}

	group.Wait()

	again, againErr := machine.Update(t.Context(), setup.ClaudeCode{}, plan, true)
	if againErr != nil || again.Changed || !strings.Contains(again.Content, `"theme": "dark"`) {
		t.Errorf("after eight runs at once: %+v, %v", again, againErr)
	}

	if leftover, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".*aigw-*")); len(leftover) > 0 {
		t.Errorf("temporary files stayed: %v", leftover)
	}
}

// A key for another gateway in Claude Code's settings would be sent in
// place of the sign-in. The run that takes it out says so once, the next
// run finds nothing to say, and Remove puts the key back.
func TestLeftoverCredential(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	machine := machineIn(home)
	client := setup.ClaudeCode{}
	path := client.Path(home, machine.Lookup)
	own := "{\n  \"env\": {\n    \"ANTHROPIC_BASE_URL\": \"https://litellm.example.com\",\n    \"ANTHROPIC_AUTH_TOKEN\": \"sk-old\"\n  },\n  \"theme\": \"dark\"\n}\n"

	if mkdirErr := os.MkdirAll(filepath.Dir(path), 0o700); mkdirErr != nil {
		t.Fatal(mkdirErr)
	}

	if writeErr := os.WriteFile(path, []byte(own), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	said := func(result setup.Result) int {
		return len(slices.DeleteFunc(slices.Clone(result.Findings), func(finding setup.Finding) bool {
			return finding.Severity != setup.Note || !strings.Contains(finding.Text, "ANTHROPIC_AUTH_TOKEN was in the file")
		}))
	}

	for run, want := range []int{1, 0} {
		result, updateErr := machine.Update(t.Context(), client, plan, false)
		if updateErr != nil {
			t.Fatal(updateErr.Display())
		}

		if strings.Contains(result.Content, "sk-old") || strings.Contains(result.Content, "litellm") {
			t.Errorf("run %d left the old gateway in the file:\n%s", run, result.Content)
		}

		if said(result) != want {
			t.Errorf("run %d said it %d times, want %d: %+v", run, said(result), want, result.Findings)
		}
	}

	if _, removeErr := machine.Remove(t.Context(), client, false); removeErr != nil {
		t.Fatal(removeErr.Display())
	}

	if content, _ := os.ReadFile(path); string(content) != own {
		t.Errorf("after Remove:\n%s\nwant\n%s", content, own)
	}
}

// A dry run shows which line with a credential goes, and not the credential.
func TestDiffHidesCredentials(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		client setup.Client
		own    string
		secret string
		want   string
		// shows is what stays readable although its key is named like a
		// credential's. Empty means the helper of Claude Code or Codex.
		shows string
	}{
		{name: "a key in Claude Code's settings", client: setup.ClaudeCode{}, secret: "sk-old-1234",
			own: "{\n  \"env\": {\n    \"ANTHROPIC_AUTH_TOKEN\": \"sk-old-1234\"\n  }\n}\n", want: `-     "ANTHROPIC_AUTH_TOKEN": "<hidden>"`},
		{name: "a token next to Codex's provider", client: setup.Codex{}, secret: "sk-old-1234",
			own: "model_provider = \"old\"\n\n[model_providers.old]\nexperimental_bearer_token = \"sk-old-1234\"\n", want: `experimental_bearer_token = "<hidden>"`},
		{name: "a key next to OpenCode's provider, and the helper", client: setup.OpenCode{}, secret: "sk-old-1234", shows: `"/opt/tools/aigw"`,
			own: "{\n  \"providers\": {\n    \"aigw\": {\n      \"settings\": {\n        \"apiKey\": \"sk-old-1234\"\n      }\n    }\n  }\n}\n", want: `-         "apiKey": "<hidden>"`},
		{name: "a key of another provider in Kilo's file, and the variable", client: setup.KiloCode{}, secret: "sk-old-1234", shows: `"apiKey": "{env:AIGW_API_KEY}"`,
			own: "{\n  \"provider\": {\n    \"aigw\": {\n      \"options\": {\n        \"apiKey\": \"sk-old-1234\"\n      }\n    }\n  }\n}\n", want: `-         "apiKey": "<hidden>"`},
		{name: "a key in Pi's file, and the command", client: setup.Pi{}, secret: "sk-old-1234", shows: `"apiKey": "!/opt/tools/aigw token"`,
			own: "{\n  \"providers\": {\n    \"aigw\": {\n      \"apiKey\": \"sk-old-1234\"\n    }\n  }\n}\n", want: `-       "apiKey": "<hidden>"`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			home := t.TempDir()
			machine := machineIn(home)
			path := tc.client.Path(home, machine.Lookup)

			if mkdirErr := os.MkdirAll(filepath.Dir(path), 0o700); mkdirErr != nil {
				t.Fatal(mkdirErr)
			}

			if writeErr := os.WriteFile(path, []byte(tc.own), 0o600); writeErr != nil {
				t.Fatal(writeErr)
			}

			result, updateErr := machine.Update(t.Context(), tc.client, plan, true)
			if updateErr != nil {
				t.Fatal(updateErr.Display())
			}

			shown := result.Diff()
			if strings.Contains(shown, tc.secret) || !strings.Contains(shown, tc.want) {
				t.Errorf("the diff shows the credential, or not its line:\n%s", shown)
			}

			if tc.shows != "" && !strings.Contains(shown, tc.shows) {
				t.Errorf("the diff hides %s:\n%s", tc.shows, shown)
			}

			if tc.shows == "" && !strings.Contains(shown, `"/opt/tools/aigw token"`) && !strings.Contains(shown, `args = ["token"]`) {
				t.Errorf("the diff hides what is no credential:\n%s", shown)
			}
		})
	}
}
