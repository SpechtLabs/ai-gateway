package setup_test

import (
	"os"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
)

// versioned is the plan of the other tests, written by a release of aigw.
func versioned(version string) setup.Plan {
	written := plan
	written.Version = version

	return written
}

// TestEveryClientSendsTheHeader holds every listed program to the header:
// the file names the version, a new version changes that and nothing else,
// what a person wrote next to it stays, and Remove takes it out.
func TestEveryClientSendsTheHeader(t *testing.T) {
	t.Parallel()

	for _, client := range setup.Clients() {
		t.Run(client.Name(), func(t *testing.T) {
			t.Parallel()

			bare, _, bareErr := client.Apply(nil, plan, setup.Record{})
			if bareErr != nil || strings.Contains(string(bare), setup.SetupHeader) {
				t.Fatalf("a plan without a version wrote the header: %v\n%s", bareErr, bare)
			}

			first, record, applyErr := client.Apply(nil, versioned("1.2.3"), setup.Record{})
			if applyErr != nil || strings.Count(string(first), setup.SetupHeader) != 1 || strings.Count(string(first), "aigw/1.2.3") != 1 {
				t.Fatalf("Apply wrote the header not once: %v\n%s", applyErr, first)
			}

			if again, _, _ := client.Apply(first, versioned("1.2.3"), record); string(again) != string(first) {
				t.Errorf("a second Apply changed the file:\n%s", again)
			}

			second, later, laterErr := client.Apply(first, versioned("1.3.0"), record)
			if laterErr != nil || string(second) != strings.Replace(string(first), "aigw/1.2.3", "aigw/1.3.0", 1) {
				t.Errorf("a new version changed more than the version: %v\n%s", laterErr, second)
			}

			for name, removes := range map[string]setup.Record{"with the Record": later, "without the Record": {}} {
				removed, removeErr := client.Remove(second, removes)
				if removeErr != nil || strings.Contains(string(removed), setup.SetupHeader) {
					t.Errorf("Remove %s left the header: %v\n%s", name, removeErr, removed)
				}
			}
		})
	}
}

func TestSetupHeader(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		version string
		want    string
	}{
		{name: "a release", version: "1.2.3", want: `"aigw/1.2.3"`},
		{name: "a release with a v", version: "v1.2.3", want: `"aigw/1.2.3"`},
		{name: "a build between releases", version: "1.2.3-dev+a1b2c3", want: `"aigw/1.2.3-dev+a1b2c3"`},
		{name: "a build without a number", version: "dev", want: `"aigw/0.0.0-dev"`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			written, _, applyErr := setup.Pi{}.Apply(nil, versioned(tc.version), setup.Record{})
			if applyErr != nil || !strings.Contains(string(written), `"X-Aigw-Setup": `+tc.want) {
				t.Errorf("Apply wrote, with %v:\n%s", applyErr, written)
			}
		})
	}
}

// Claude Code keeps all its headers in one string, a line for each, so the
// gateway's line has to find its place among a person's own.
func TestClaudeCodeHeaders(t *testing.T) {
	t.Parallel()

	settings := func(headers string) string {
		return "{\n  \"env\": {\n    \"ANTHROPIC_CUSTOM_HEADERS\": \"" + headers + "\"\n  }\n}\n"
	}

	cases := []struct {
		name    string
		own     string
		want    string
		removed string
	}{
		{name: "no headers", own: "{}\n", want: `"ANTHROPIC_CUSTOM_HEADERS": "X-Aigw-Setup: aigw/1.2.3"`, removed: "{}\n"},
		{name: "a header of the person's", own: settings(`X-Team: blue`),
			want: `"ANTHROPIC_CUSTOM_HEADERS": "X-Team: blue\nX-Aigw-Setup: aigw/1.2.3"`, removed: settings(`X-Team: blue`)},
		{name: "an older version between two headers, in small letters", own: settings(`X-Team: blue\nx-aigw-setup: aigw/1.0.0\nX-Site: north`),
			want: `"ANTHROPIC_CUSTOM_HEADERS": "X-Team: blue\nX-Aigw-Setup: aigw/1.2.3\nX-Site: north"`, removed: settings(`X-Team: blue\nX-Site: north`)},
		{name: "the same version", own: settings(`X-Aigw-Setup: aigw/1.2.3`),
			want: `"ANTHROPIC_CUSTOM_HEADERS": "X-Aigw-Setup: aigw/1.2.3"`, removed: "{}\n"},
		{name: "a value that is no string stays", own: "{\n  \"env\": {\n    \"ANTHROPIC_CUSTOM_HEADERS\": 7\n  }\n}\n",
			want: `"ANTHROPIC_CUSTOM_HEADERS": 7`, removed: "{\n  \"env\": {\n    \"ANTHROPIC_CUSTOM_HEADERS\": 7\n  }\n}\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			written, record, applyErr := setup.ClaudeCode{}.Apply([]byte(tc.own), versioned("1.2.3"), setup.Record{})
			if applyErr != nil || !strings.Contains(string(written), tc.want) {
				t.Fatalf("Apply wrote, with %v:\n%s", applyErr, written)
			}

			if removed, removeErr := (setup.ClaudeCode{}).Remove(written, record); removeErr != nil || string(removed) != tc.removed {
				t.Errorf("Remove left, with %v:\n%s", removeErr, removed)
			}
		})
	}
}

// A person who keeps Codex's headers on one line keeps them, and the
// gateway works without its own.
func TestCodexKeepsHeadersOnOneLine(t *testing.T) {
	t.Parallel()

	own := "[model_providers.aigw]\nhttp_headers = { \"X-Team\" = \"blue\" }\n"

	written, _, applyErr := setup.Codex{}.Apply([]byte(own), versioned("1.2.3"), setup.Record{})
	if applyErr != nil || !strings.Contains(string(written), `http_headers = { "X-Team" = "blue" }`) || strings.Contains(string(written), setup.SetupHeader) {
		t.Errorf("Apply wrote, with %v:\n%s", applyErr, written)
	}
}

// TestOnlyTheVersionDiffers checks for every program that a file an older
// aigw wrote counts as up to date, that a run brings the version along
// without a word and without giving up the copy of the file as it was, and
// that any other difference still counts.
func TestOnlyTheVersionDiffers(t *testing.T) {
	t.Parallel()

	for _, client := range setup.Clients() {
		t.Run(client.Name(), func(t *testing.T) {
			t.Parallel()

			home := t.TempDir()
			machine := machineIn(home)
			path := client.Path(home, machine.Lookup)

			first, firstErr := machine.Update(t.Context(), client, versioned("1.2.3"), false)
			if firstErr != nil || !first.Changed || first.Refreshed {
				t.Fatalf("the first run = %+v, %v", first, firstErr)
			}

			newer := versioned("1.3.0")

			looked, lookErr := machine.Update(t.Context(), client, newer, true)
			if lookErr != nil || looked.Changed || !looked.Refreshed || !strings.Contains(mustRead(t, path), "aigw/1.2.3") {
				t.Errorf("a dry run with a newer aigw = changed %t, refreshed %t, %v", looked.Changed, looked.Refreshed, lookErr)
			}

			moved := newer
			moved.Gateway = "https://other.example.com"

			if other, otherErr := machine.Update(t.Context(), client, moved, true); otherErr != nil || !other.Changed || other.Refreshed {
				t.Errorf("a dry run with a newer aigw and another gateway = changed %t, refreshed %t, %v", other.Changed, other.Refreshed, otherErr)
			}

			ran, runErr := machine.Update(t.Context(), client, newer, false)
			if runErr != nil || ran.Changed || !ran.Refreshed || ran.Backup != "" {
				t.Errorf("a run with a newer aigw = changed %t, refreshed %t, backup %q, %v", ran.Changed, ran.Refreshed, ran.Backup, runErr)
			}

			if written := mustRead(t, path); !strings.Contains(written, "aigw/1.3.0") || strings.Contains(written, "aigw/1.2.3") {
				t.Errorf("the run left the old version:\n%s", written)
			}

			if _, statErr := os.Stat(path + ".bak"); statErr == nil {
				t.Error("the run made a copy of a file that only got a new version")
			}

			if after, afterErr := machine.Update(t.Context(), client, newer, true); afterErr != nil || after.Changed || after.Refreshed {
				t.Errorf("a dry run after the run = changed %t, refreshed %t, %v", after.Changed, after.Refreshed, afterErr)
			}
		})
	}
}

// A file from an aigw that wrote no header gets one, and that is a change
// a person is told about. The result also says that the header is all that
// is missing, and doesn't say so when more differs.
func TestFirstHeaderIsAChange(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	machine := machineIn(home)

	if _, firstErr := machine.Update(t.Context(), setup.Codex{}, plan, false); firstErr != nil {
		t.Fatal(firstErr.Display())
	}

	if result, updateErr := machine.Update(t.Context(), setup.Codex{}, versioned("1.2.3"), true); updateErr != nil || !result.Changed || result.Refreshed || !result.Unversioned {
		t.Errorf("Update = changed %t, refreshed %t, unversioned %t, %v", result.Changed, result.Refreshed, result.Unversioned, updateErr)
	}

	moved := versioned("1.2.3")
	moved.Gateway = "https://other.example.com"

	if result, updateErr := machine.Update(t.Context(), setup.Codex{}, moved, true); updateErr != nil || !result.Changed || result.Unversioned {
		t.Errorf("Update with another gateway = changed %t, unversioned %t, %v", result.Changed, result.Unversioned, updateErr)
	}

	if result, updateErr := machine.Update(t.Context(), setup.Codex{}, versioned("1.2.3"), false); updateErr != nil || !result.Changed || result.Backup == "" {
		t.Errorf("the run that adds the header = changed %t, backup %q, %v", result.Changed, result.Backup, updateErr)
	}

	if result, updateErr := machine.Update(t.Context(), setup.Codex{}, versioned("1.2.3"), true); updateErr != nil || result.Changed || result.Unversioned {
		t.Errorf("Update after the run = changed %t, unversioned %t, %v", result.Changed, result.Unversioned, updateErr)
	}
}

// A person's headers often carry a key, so a diff hides a line of headers
// unless the gateway's own is all it holds.
func TestDiffHidesHeaders(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	machine := machineIn(home)
	path := setup.ClaudeCode{}.Path(home, machine.Lookup)

	mustWrite(t, path, "{\n  \"env\": {\n    \"ANTHROPIC_CUSTOM_HEADERS\": \"X-Key: sk-old-1234\"\n  }\n}\n", 0o600)

	result, updateErr := machine.Update(t.Context(), setup.ClaudeCode{}, versioned("1.2.3"), true)
	if updateErr != nil {
		t.Fatal(updateErr.Display())
	}

	if shown := result.Diff(); strings.Contains(shown, "sk-old-1234") || !strings.Contains(shown, `"ANTHROPIC_CUSTOM_HEADERS": "<hidden>"`) {
		t.Errorf("the diff shows the key, or not its line:\n%s", shown)
	}

	fresh, freshErr := machineIn(t.TempDir()).Update(t.Context(), setup.ClaudeCode{}, versioned("1.2.3"), true)
	if freshErr != nil {
		t.Fatal(freshErr.Display())
	}

	if shown := fresh.Diff(); !strings.Contains(shown, `"ANTHROPIC_CUSTOM_HEADERS": "X-Aigw-Setup: aigw/1.2.3"`) {
		t.Errorf("the diff hides the gateway's own header:\n%s", shown)
	}
}
