package client_test

import (
	"net/http"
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
			name:   "tags without a release",
			header: map[string]string{"User-Agent": "curl/8.7.1", "X-Litellm-Tags": "team-a,v-2"},
			want:   client.Info{Name: "curl", Version: "8.7.1"},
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
