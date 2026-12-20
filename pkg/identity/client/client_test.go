package client_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/identity/client"
)

func TestDetect(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		header map[string]string
		want   client.Info
	}{
		{
			name:   "claude code",
			header: map[string]string{"User-Agent": "claude-cli/2.1.345 (external, cli)", "X-Claude-Code-Session-Id": "s1", "X-Aigw-Setup": "acme/1.4.0"},
			want:   client.Info{Name: "claude-code", Version: "2.1.345", Entrypoint: "cli", SetupTool: "acme", SetupVersion: "1.4.0", Session: "s1"},
		},
		{
			name:   "codex",
			header: map[string]string{"User-Agent": "codex_cli_rs/0.178.0 (Mac OS 26.2.0; arm64)", "Originator": "codex_cli_rs", "Session_id": "s2"},
			want:   client.Info{Name: "codex", Version: "0.178.0", Entrypoint: "codex_cli_rs", Session: "s2"},
		},
		{
			name:   "a tool written for LiteLLM",
			header: map[string]string{"User-Agent": "opencode/1.2.3", "X-Litellm-Tags": "team-a, acme-2026.11.0,sbx-namespace:x"},
			want:   client.Info{Name: "opencode", Version: "1.2.3", SetupTool: "acme", SetupVersion: "2026.11.0"},
		},
		{
			name:   "codex as a desktop app",
			header: map[string]string{"User-Agent": "Codex Desktop/1.2 (Mac OS 26.2.0; arm64)", "Thread-Id": "t1"},
			want:   client.Info{Name: "codex", Version: "1.2", Session: "t1"},
		},
		{
			name:   "codex as a desktop app, as its originator spells it",
			header: map[string]string{"User-Agent": "codex_desktop/1.2.0", "Originator": "codex_desktop"},
			want:   client.Info{Name: "codex", Version: "1.2.0", Entrypoint: "codex_desktop"},
		},
		{
			name:   "a name in capitals",
			header: map[string]string{"User-Agent": "OpenCode/1.2.3"},
			want:   client.Info{Name: "opencode", Version: "1.2.3"},
		},
		{
			name:   "the session of a tool written for LiteLLM",
			header: map[string]string{"User-Agent": "curl/8.7.1", "X-Litellm-Session-Id": "s3"},
			want:   client.Info{Name: "curl", Version: "8.7.1", Session: "s3"},
		},
		{
			name:   "a development build of a setup tool",
			header: map[string]string{"X-Litellm-Tags": "acme-2026.11.0-dev"},
			want:   client.Info{SetupTool: "acme", SetupVersion: "2026.11.0-dev"},
		},
		{
			name:   "a build of a setup tool with its commit",
			header: map[string]string{"X-Litellm-Tags": "team-a,acme-2026.11.0+a1b2c3"},
			want:   client.Info{SetupTool: "acme", SetupVersion: "2026.11.0+a1b2c3"},
		},
		{
			name:   "a tag that only looks like a release",
			header: map[string]string{"X-Litellm-Tags": "acme-2026.11.0 dev,acme-2026.11"},
			want:   client.Info{},
		},
		{
			name:   "tags without a release",
			header: map[string]string{"User-Agent": "curl/8.7.1", "X-Litellm-Tags": "team-a,v-2"},
			want:   client.Info{Name: "curl", Version: "8.7.1"},
		},
		{
			name:   "opencode",
			header: map[string]string{"User-Agent": "opencode/latest/2.6.4/cli", "X-Session-Id": "s4", "X-Opencode-Session-Id": "s5"},
			want:   client.Info{Name: "opencode", Version: "2.6.4", Session: "s5"},
		},
		{
			name:   "a kilo subagent stays in the session that started it",
			header: map[string]string{"User-Agent": "Kilo-Code/7.10.0 ai-sdk/provider-utils/4.0.33 runtime/bun/1.4.4", "X-Session-Id": "s6", "X-Parent-Session-Id": "s0"},
			want:   client.Info{Name: "kilo", Version: "7.10.0", Session: "s0", Agent: "s6"},
		},
		{
			name: "an opencode subagent of a subagent stays in the session of the main agent",
			header: map[string]string{
				"User-Agent": "opencode/latest/2.6.4/cli", "X-Session-Id": "root", "X-Opencode-Session": "root",
				"X-Opencode-Session-Id": "grandchild", "X-Opencode-Parent-Session-Id": "child", "X-Parent-Session-Id": "child",
			},
			want: client.Info{Name: "opencode", Version: "2.6.4", Session: "root", Agent: "grandchild", AgentParent: "child"},
		},
		{
			name: "a codex agent started by another subagent",
			header: map[string]string{
				"User-Agent": "codex_cli_rs/0.179.0", "Session-Id": "root", "Thread-Id": "t2", "X-Codex-Parent-Thread-Id": "t1",
				"X-Openai-Subagent": "collab_spawn", "X-Codex-Turn-Metadata": `{"agent_name":"/root/tests/unit"}`,
			},
			want: client.Info{Name: "codex", Version: "0.179.0", Session: "root", Agent: "t2", AgentName: "/root/tests/unit", AgentParent: "t1"},
		},
		{
			name: "a codex agent whose name can't be read keeps its kind",
			header: map[string]string{
				"User-Agent": "codex_cli_rs/0.179.0", "Session-Id": "root", "Thread-Id": "t2", "X-Codex-Parent-Thread-Id": "root",
				"X-Openai-Subagent": "collab_spawn", "X-Codex-Turn-Metadata": `{"agent_name":`,
			},
			want: client.Info{Name: "codex", Version: "0.179.0", Session: "root", Agent: "t2", AgentName: "collab_spawn"},
		},
		{
			name: "a name with a character that isn't printable is left out, and a long one is cut",
			header: map[string]string{
				"User-Agent": "codex_cli_rs/0.179.0", "Session-Id": "root", "Thread-Id": strings.Repeat("t", 200), "X-Codex-Parent-Thread-Id": "root",
				"X-Openai-Subagent": "collab_spawn", "X-Codex-Turn-Metadata": `{"agent_name":"/root/\u001b[31mred"}`,
			},
			want: client.Info{Name: "codex", Version: "0.179.0", Session: "root", Agent: strings.Repeat("t", 128)},
		},
		{
			name:   "a kind with a space in it is kept",
			header: map[string]string{"User-Agent": "codex_cli_rs/0.179.0", "Session-Id": "root", "Thread-Id": "t2", "X-Codex-Parent-Thread-Id": "root", "X-Openai-Subagent": "security review"},
			want:   client.Info{Name: "codex", Version: "0.179.0", Session: "root", Agent: "t2", AgentName: "security review"},
		},
		{
			name:   "a codex subagent that names no session lands in the thread that started it",
			header: map[string]string{"User-Agent": "codex_cli_rs/0.150.0", "Thread-Id": "t2", "X-Codex-Parent-Thread-Id": "t1", "X-Openai-Subagent": "review"},
			want:   client.Info{Name: "codex", Version: "0.150.0", Session: "t1", Agent: "t2", AgentName: "review"},
		},
		{
			name:   "pi",
			header: map[string]string{"User-Agent": "pi/1.10.0 (darwin; node/v26.15.0; arm64)", "Session_id": "s7", "X-Session-Affinity": "s7"},
			want:   client.Info{Name: "pi", Version: "1.10.0", Session: "s7"},
		},
		{
			name:   "pi with a Messages request",
			header: map[string]string{"User-Agent": "pi/1.10.0 (darwin; node/v26.15.0; arm64)", "X-Session-Affinity": "s8"},
			want:   client.Info{Name: "pi", Version: "1.10.0", Session: "s8"},
		},
		{
			name:   "zed",
			header: map[string]string{"User-Agent": "Zed/0.215.3 (macos; aarch64)"},
			want:   client.Info{Name: "zed", Version: "0.215.3"},
		},
		{
			name:   "set up by aigw",
			header: map[string]string{"X-Aigw-Setup": "aigw/1.4.0"},
			want:   client.Info{SetupTool: "aigw", SetupVersion: "1.4.0"},
		},
		{
			name:   "set up by a development build of aigw",
			header: map[string]string{"X-Aigw-Setup": "aigw/1.4.0-dev"},
			want:   client.Info{SetupTool: "aigw", SetupVersion: "1.4.0-dev"},
		},
		{
			name:   "set up by a build of aigw with its commit",
			header: map[string]string{"X-Aigw-Setup": "aigw/1.4.0-dev+a1b2c3"},
			want:   client.Info{SetupTool: "aigw", SetupVersion: "1.4.0-dev+a1b2c3"},
		},
		{
			name:   "the gateway's own header wins",
			header: map[string]string{"X-Aigw-Setup": "acme/2.0.0", "X-Litellm-Tags": "acme-1.0.0"},
			want:   client.Info{SetupTool: "acme", SetupVersion: "2.0.0"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			header := http.Header{}
			for name, value := range tc.header {
				header.Set(name, value)
			}

			if got := client.Detect(header); got != tc.want {
				t.Errorf("Detect() = %+v\nwant     %+v", got, tc.want)
			}
		})
	}
}

func TestTags(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		header map[string][]string
		want   []string
	}{
		{name: "none"},
		{name: "the gateway's header", header: map[string][]string{"X-Aigw-Tags": {"ci, nightly"}}, want: []string{"ci", "nightly"}},
		{name: "LiteLLM's header", header: map[string][]string{"X-Litellm-Tags": {"team-a,acme-2026.11.0,sbx-namespace:x"}}, want: []string{"team-a", "acme-2026.11.0", "sbx-namespace:x"}},
		{name: "both, and one tag twice", header: map[string][]string{"X-Aigw-Tags": {"ci"}, "X-Litellm-Tags": {"ci,team-a"}}, want: []string{"ci", "team-a"}},
		{name: "a header sent twice", header: map[string][]string{"X-Aigw-Tags": {"a", "b"}}, want: []string{"a", "b"}},
		{name: "empty ones", header: map[string][]string{"X-Aigw-Tags": {",, ci ,"}}, want: []string{"ci"}},
		{
			name:   "unsafe ones",
			header: map[string][]string{"X-Aigw-Tags": {`ci,<script>,a b,"quoted",-dash,ok_1,line\nbreak,` + "caf\u00e9"}},
			want:   []string{"ci", "ok_1"},
		},
		{name: "one that is too long", header: map[string][]string{"X-Aigw-Tags": {strings.Repeat("a", 65) + "," + strings.Repeat("b", 64)}}, want: []string{strings.Repeat("b", 64)}},
		{name: "more than eight", header: map[string][]string{"X-Aigw-Tags": {"1,2,3,4,5,6,7,8,9,10"}}, want: []string{"1", "2", "3", "4", "5", "6", "7", "8"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := client.Tags(http.Header(tc.header)); !slices.Equal(got, tc.want) {
				t.Errorf("Tags() = %q, want %q", got, tc.want)
			}
		})
	}
}

// Every file in testdata holds requests a real program sent, with what the
// gateway has to read from each. The requests of a subagent have to land in
// the session of the main agent, as an agent of their own.
func TestDetectReadsWhatProgramsSent(t *testing.T) {
	t.Parallel()

	files, globErr := filepath.Glob("testdata/*.json")
	if globErr != nil || len(files) == 0 {
		t.Fatalf("no captured requests: %v", globErr)
	}

	for _, file := range files {
		content, readErr := os.ReadFile(file)
		if readErr != nil {
			t.Fatal(readErr)
		}

		var captured struct {
			Requests []struct {
				What    string            `json:"what"`
				Headers map[string]string `json:"headers"`
				Want    struct {
					Session     string `json:"session"`
					Agent       string `json:"agent"`
					AgentName   string `json:"agentName"`
					AgentParent string `json:"agentParent"`
				} `json:"want"`
			} `json:"requests"`
		}

		if decodeErr := json.Unmarshal(content, &captured); decodeErr != nil {
			t.Fatalf("%s: %v", file, decodeErr)
		}

		for _, request := range captured.Requests {
			t.Run(filepath.Base(file)+"/"+request.What, func(t *testing.T) {
				t.Parallel()

				header := http.Header{}
				for name, value := range request.Headers {
					header.Set(name, value)
				}

				got := client.Detect(header)
				if got.Session == "" || got.Session != request.Want.Session || got.Agent != request.Want.Agent ||
					got.AgentName != request.Want.AgentName || got.AgentParent != request.Want.AgentParent {
					t.Errorf("Detect() = session %q, agent %q, name %q, parent %q, want %+v", got.Session, got.Agent, got.AgentName, got.AgentParent, request.Want)
				}
			})
		}
	}
}
