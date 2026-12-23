package setup_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
)

// served is the plan of the other tests with two MCP servers: one the
// gateway names by its whole address, and one by a path.
func served(keys ...string) setup.Plan {
	with := plan
	with.ServersKnown = true

	for _, key := range keys {
		with.Servers = append(with.Servers, setup.Server{Key: key, URL: "/mcp/" + key})
	}

	return with
}

const (
	// claudeState is `.claude.json` as Claude Code and a person leave it.
	claudeState = `{
  "numStartups": 12,
  "mcpServers": {
    "mine": {
      "type": "http",
      "url": "https://mcp.example.org",
      "headersHelper": "/opt/bin/my-headers"
    }
  },
  "projects": {}
}
`

	codexServers = `
[mcp_servers.mine]
url = "https://mcp.example.org"
bearer_token_env_var = "MINE"
`

	openCodeOwn = `{
  // my servers
  "mcp": {
    "servers": {
      "mine": { "type": "remote", "url": "https://mcp.example.org", "identity": "aigw" },
    },
  },
}
`
)

// tooled lists the files that get MCP servers, with a file of the person's
// that has a server of their own in it.
func tooled() map[string]struct {
	client setup.Client
	own    string
} {
	return map[string]struct {
		client setup.Client
		own    string
	}{
		"claude":   {client: setup.ClaudeCode{}.ToolFile(), own: claudeState},
		"codex":    {client: setup.Codex{}, own: codexOwn + codexServers},
		"opencode": {client: setup.OpenCode{}, own: openCodeOwn},
	}
}

func TestServersAreWritten(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		client setup.Client
		plan   setup.Plan
		want   []string
		gone   []string
	}{
		{name: "claude: an entry with the helper for each server", client: setup.ClaudeCode{}.ToolFile(), plan: served("github", "docs"),
			want: []string{"{\n  \"mcpServers\": {\n    \"aigw-github\": {\n      \"type\": \"http\",\n      \"url\": \"https://ai.example.com/mcp/github\",\n      \"headersHelper\": \"/opt/tools/aigw mcp headers\"\n    },\n    \"aigw-docs\": {"}},
		{name: "claude: a path with a space is quoted for the shell", client: setup.ClaudeCode{}.ToolFile(),
			plan: setup.Plan{Gateway: "https://ai.example.com", Program: "/Users/Eva Example/bin/aigw", ServersKnown: true, Servers: []setup.Server{{Key: "docs", URL: "/mcp/docs"}}},
			want: []string{`"headersHelper": "'/Users/Eva Example/bin/aigw' mcp headers"`}},
		{name: "claude: a whole address is taken as it is", client: setup.ClaudeCode{}.ToolFile(),
			plan: setup.Plan{Gateway: "https://ai.example.com", Program: "aigw", ServersKnown: true, Servers: []setup.Server{{Key: "docs", URL: "https://tools.example.com/mcp/docs"}}},
			want: []string{`"url": "https://tools.example.com/mcp/docs"`}, gone: []string{"ai.example.com"}},
		{name: "claude: a key that is no name, a server without an address and a second one of a key are left out", client: setup.ClaudeCode{}.ToolFile(),
			plan: setup.Plan{Gateway: "https://ai.example.com", Program: "aigw", ServersKnown: true, Servers: []setup.Server{
				{Key: "a b", URL: "/mcp/a"}, {Key: "none"}, {Key: "docs", URL: "/mcp/docs"}, {Key: "docs", URL: "/mcp/again"}}},
			want: []string{`"aigw-docs"`}, gone: []string{"a b", "aigw-none", "again"}},
		{name: "codex: a table with the helper for each server", client: setup.Codex{}, plan: served("github", "docs"),
			want: []string{"\n[mcp_servers.aigw-github]\nurl = \"https://ai.example.com/mcp/github\"\nhttp_headers_helper = \"/opt/tools/aigw mcp headers\"\n\n[mcp_servers.aigw-docs]\nurl = \"https://ai.example.com/mcp/docs\"\n"}},
		{name: "opencode: a server that shares the gateway's identity", client: setup.OpenCode{}, plan: served("github"),
			want: []string{"\"mcp\": {\n    \"servers\": {\n      \"aigw-github\": {\n        \"type\": \"remote\",\n        \"url\": \"https://ai.example.com/mcp/github\",\n        \"identity\": \"aigw\"\n      }\n    }\n  }"}},
		{name: "claude: no servers, no file", client: setup.ClaudeCode{}.ToolFile(), plan: served()},
		{name: "claude: servers the gateway wasn't asked for, no file", client: setup.ClaudeCode{}.ToolFile(), plan: plan},
		{name: "codex: no servers, no table", client: setup.Codex{}, plan: served(), gone: []string{"mcp_servers"}},
		{name: "opencode: no servers, no member", client: setup.OpenCode{}, plan: served(), gone: []string{`"mcp"`}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			written, record, applyErr := tc.client.Apply(nil, tc.plan, setup.Record{})
			if applyErr != nil {
				t.Fatal(applyErr.Display())
			}

			if len(tc.want) == 0 && len(tc.gone) == 0 && (len(written) != 0 || len(record.Servers) != 0) {
				t.Errorf("Apply() = %q with the servers %q, want nothing", written, record.Servers)
			}

			for _, want := range tc.want {
				if !strings.Contains(string(written), want) {
					t.Errorf("no %s in\n%s", want, written)
				}
			}

			for _, gone := range tc.gone {
				if strings.Contains(string(written), gone) {
					t.Errorf("%s is in\n%s", gone, written)
				}
			}

			// No file gets a token, and the same plan changes nothing.
			if strings.Contains(string(written), "Bearer") || strings.Contains(string(written), "Authorization") {
				t.Errorf("the file holds a credential:\n%s", written)
			}

			if again, same, _ := tc.client.Apply(written, tc.plan, record); string(again) != string(written) || !slices.Equal(same.Servers, record.Servers) {
				t.Errorf("a second Apply changed the file or the Record %q:\n%s", same.Servers, again)
			}
		})
	}
}

// TestServersFollowTheGateway runs every file through what happens over
// time: servers come, one leaves, the gateway can't be asked, all leave.
// The person's own server is in the file throughout.
func TestServersFollowTheGateway(t *testing.T) {
	t.Parallel()

	for name, file := range tooled() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			mine := func(step string, content []byte) {
				t.Helper()

				if !strings.Contains(string(content), "https://mcp.example.org") || !strings.Contains(string(content), "mine") {
					t.Fatalf("%s: the person's own server is gone:\n%s", step, content)
				}
			}

			both, first, applyErr := file.client.Apply([]byte(file.own), served("github", "docs"), setup.Record{})
			if applyErr != nil {
				t.Fatal(applyErr.Display())
			}

			mine("two servers", both)

			if !slices.Equal(first.Servers, []string{"aigw-github", "aigw-docs"}) || !strings.Contains(string(both), "aigw-github") || !strings.Contains(string(both), "/mcp/docs") {
				t.Fatalf("Apply() recorded %q and wrote\n%s", first.Servers, both)
			}

			one, second, _ := file.client.Apply(both, served("docs"), first)
			mine("one server left the list", one)

			if !slices.Equal(second.Servers, []string{"aigw-docs"}) || strings.Contains(string(one), "github") || !strings.Contains(string(one), "aigw-docs") {
				t.Errorf("after github left, the Record names %q and the file is\n%s", second.Servers, one)
			}

			// A run that couldn't ask the gateway keeps what is there, and
			// what it knows about it.
			unasked, third, _ := file.client.Apply(one, plan, second)
			if !strings.Contains(string(unasked), "aigw-docs") || !slices.Equal(third.Servers, second.Servers) {
				t.Errorf("without the gateway's list, the Record names %q and the file is\n%s", third.Servers, unasked)
			}

			none, last, _ := file.client.Apply(unasked, served(), third)
			mine("every server left the list", none)

			if len(last.Servers) != 0 || strings.Contains(string(none), "aigw-docs") {
				t.Errorf("after every server left, the Record names %q and the file is\n%s", last.Servers, none)
			}
		})
	}
}

func TestServersAreRemoved(t *testing.T) {
	t.Parallel()

	for name, file := range tooled() {
		for _, lost := range []bool{false, true} {
			t.Run(name+map[bool]string{false: ": with the Record", true: ": without the Record"}[lost], func(t *testing.T) {
				t.Parallel()

				// The person's file is what Apply without servers leaves,
				// so that only the servers differ.
				own, _, ownErr := file.client.Apply([]byte(file.own), served(), setup.Record{})
				if ownErr != nil {
					t.Fatal(ownErr.Display())
				}

				written, record, applyErr := file.client.Apply(own, served("github", "docs"), setup.Record{})
				if applyErr != nil || !strings.Contains(string(written), "aigw-github") {
					t.Fatalf("Apply() = %v\n%s", applyErr, written)
				}

				if lost {
					record = setup.Record{}
				}

				removed, removeErr := file.client.Remove(written, record)
				if removeErr != nil {
					t.Fatal(removeErr.Display())
				}

				if strings.Contains(string(removed), "aigw-") || strings.Contains(string(removed), "mcp headers") {
					t.Errorf("Remove left a server of the gateway:\n%s", removed)
				}

				if !strings.Contains(string(removed), "https://mcp.example.org") {
					t.Errorf("Remove took the person's own server:\n%s", removed)
				}
			})
		}
	}
}

// TestOwnServerWithThePrefixStays: without a Record, only an entry that
// signs in through aigw is the gateway's. One a person named `aigw-…` for
// another server is theirs.
func TestOwnServerWithThePrefixStays(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		client setup.Client
		file   string
	}{
		{name: "claude", client: setup.ClaudeCode{}.ToolFile(), file: `{"mcpServers":{"aigw-mine":{"type":"http","url":"https://mcp.example.org","headersHelper":"/opt/bin/my-headers"}}}`},
		{name: "codex", client: setup.Codex{}, file: "[mcp_servers.aigw-mine]\nurl = \"https://mcp.example.org\"\nhttp_headers_helper = \"/opt/bin/my-headers\"\n"},
		{name: "opencode", client: setup.OpenCode{}, file: `{"mcp":{"servers":{"aigw-mine":{"type":"remote","url":"https://mcp.example.org","identity":"acme"}}}}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			removed, removeErr := tc.client.Remove([]byte(tc.file), setup.Record{})
			if removeErr != nil || !strings.Contains(string(removed), "aigw-mine") {
				t.Errorf("Remove() = %v\n%s", removeErr, removed)
			}

			applied, _, applyErr := tc.client.Apply([]byte(tc.file), served("docs"), setup.Record{})
			if applyErr != nil || !strings.Contains(string(applied), "aigw-mine") || !strings.Contains(string(applied), "aigw-docs") {
				t.Errorf("Apply() = %v\n%s", applyErr, applied)
			}
		})
	}
}

func TestTooled(t *testing.T) {
	t.Parallel()

	cases := []struct {
		client setup.Client
		tooled bool
		files  int
	}{
		{client: setup.ClaudeCode{}, tooled: true, files: 2},
		{client: setup.Codex{}, tooled: true, files: 1},
		{client: setup.OpenCode{}, tooled: true, files: 1},
		{client: setup.KiloCode{}, files: 1},
		{client: setup.Pi{}, files: 1},
		{client: setup.Zed{}, files: 1},
	}

	for _, tc := range cases {
		t.Run(tc.client.Name(), func(t *testing.T) {
			t.Parallel()

			if _, tooled := tc.client.(setup.Tooled); tooled != tc.tooled {
				t.Errorf("Tooled = %v, want %v", tooled, tc.tooled)
			}

			files := setup.Files(tc.client)
			if len(files) != tc.files || files[0] != tc.client {
				t.Fatalf("Files() = %v, want %d with the program first", files, tc.files)
			}

			// A program that can't renew a sign-in gets no server, whatever
			// the plan says.
			written, record, applyErr := tc.client.Apply(nil, served("github"), setup.Record{})
			if applyErr != nil {
				t.Fatal(applyErr.Display())
			}

			if has := strings.Contains(string(written), "/mcp/github") || len(record.Servers) > 0; has != (tc.tooled && tc.files == 1) {
				t.Errorf("the settings file has the server = %v:\n%s", has, written)
			}

			for _, file := range files[1:] {
				if file.Name() != tc.client.Name() || file.Title() != tc.client.Title() {
					t.Errorf("the file for the servers is named %q, %q", file.Name(), file.Title())
				}
			}
		})
	}
}

func TestClaudeServersPath(t *testing.T) {
	t.Parallel()

	moved := t.TempDir()
	old := t.TempDir()

	if writeErr := os.WriteFile(filepath.Join(old, ".config.json"), []byte("{}\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	cases := []struct {
		name      string
		directory string
		want      string
	}{
		{name: "in the home", want: "/home/eva/.claude.json"},
		{name: "in the directory CLAUDE_CONFIG_DIR names", directory: moved, want: filepath.Join(moved, ".claude.json")},
		{name: "the file of an older Claude Code in that directory", directory: old, want: filepath.Join(old, ".config.json")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			lookup := func(name string) (string, bool) {
				return tc.directory, name == "CLAUDE_CONFIG_DIR" && tc.directory != ""
			}

			if got := (setup.ClaudeCode{}).ToolFile().Path("/home/eva", lookup); got != tc.want {
				t.Errorf("Path() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestMachineKeepsServersInBothFiles runs Claude Code's two files through
// Machine: the servers land in `.claude.json`, leave it again, and a file
// that held nothing else is gone afterwards.
func TestMachineKeepsServersInBothFiles(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	machine := setup.Machine{Home: home, Lookup: nothing, State: filepath.Join(home, "state", "setup.json")}

	for _, file := range setup.Files(setup.ClaudeCode{}) {
		if _, updateErr := machine.Update(t.Context(), file, served("github"), false); updateErr != nil {
			t.Fatal(updateErr.Display())
		}
	}

	tools := setup.ClaudeCode{}.ToolFile()

	preview, previewErr := machine.Update(t.Context(), tools, served("docs"), true)
	if previewErr != nil || !strings.Contains(preview.Diff(), `-     "aigw-github"`) || !strings.Contains(preview.Diff(), `+     "aigw-docs"`) {
		t.Errorf("the preview of another list = %v\n%s", previewErr, preview.Diff())
	}

	if same, sameErr := machine.Update(t.Context(), tools, served("github"), true); sameErr != nil || same.Changed {
		t.Errorf("the same list would change the file: %v\n%s", sameErr, same.Diff())
	}

	removed, removeErr := machine.Remove(t.Context(), tools, false)
	if removeErr != nil || !removed.Removed {
		t.Errorf("Remove() = %+v, %v, want the file gone", removed, removeErr)
	}
}
