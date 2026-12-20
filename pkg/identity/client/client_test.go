package client_test

import (
	"net/http"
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
			name:   "kilo, started by another session",
			header: map[string]string{"User-Agent": "Kilo-Code/7.10.0 ai-sdk/provider-utils/4.0.33 runtime/bun/1.4.4", "X-Session-Id": "s6", "X-Parent-Session-Id": "s0"},
			want:   client.Info{Name: "kilo", Version: "7.10.0", Session: "s6"},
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
