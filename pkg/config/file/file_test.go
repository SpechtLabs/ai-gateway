package file_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config/file"
)

func localConfig(t *testing.T) string {
	t.Helper()

	content, readErr := os.ReadFile("../../../deploy/local/aigw.yaml")
	if readErr != nil {
		t.Fatal(readErr)
	}

	return string(content)
}

func TestLoad(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		old, new  string
		env       map[string]string
		wantError string
	}{
		{name: "the local configuration"},
		{name: "unknown key", old: "modelAccess:", new: "modelAcces:", wantError: "doesn't understand"},
		{name: "unknown nested key", old: "reapInterval:", new: "reapIntervall:", wantError: "doesn't understand"},
		{name: "a missing price", old: "price: { input: 8, ", new: "price: { ", wantError: "is incomplete"},
		{name: "a mock in production", old: "development: true", new: "development: false", wantError: "Remove the mock upstream"},
		{name: "a grant for an unknown group of models", old: "models: [sonnet, haiku]", new: "models: [sonet]", wantError: `"sonet"`},
		{name: "an unknown upstream in a route", old: "[anthropic, vercel, mock]", new: "[antropic]", wantError: `"antropic"`},
		{name: "an unknown retention", old: "retention: none", new: "retention: zero", wantError: `"zero"`},
		{name: "an alias to nowhere", old: "claude-opus-5: claude-opus-5-5", new: "claude-opus-5: gone", wantError: `"gone"`},
		{name: "no audience", old: `audiences: [aigw-local, aigw-admin, "http://candidate:8080"]`, new: "audiences: []", wantError: "Set `audiences`"},
		{name: "a variable without a value", old: "redis:6379", new: "${REDIS}", wantError: "REDIS"},
		{name: "a variable with a value", old: "redis:6379", new: "${REDIS}", env: map[string]string{"REDIS": "other:1"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			content := localConfig(t)
			if tc.old != "" && !strings.Contains(content, tc.old) {
				t.Fatalf("the local configuration has no %q", tc.old)
			}

			path := filepath.Join(t.TempDir(), "aigw.yaml")
			if writeErr := os.WriteFile(path, []byte(strings.Replace(content, tc.old, tc.new, 1)), 0o600); writeErr != nil {
				t.Fatal(writeErr)
			}

			_, loadErr := file.Load(path, func(name string) (string, bool) { value, set := tc.env[name]; return value, set })
			if tc.wantError == "" {
				if loadErr != nil {
					t.Fatalf("Load failed: %v %v", loadErr, loadErr.Advice())
				}

				return
			}

			if loadErr == nil {
				t.Fatal("Load succeeded, want an error")
			}

			if message := loadErr.Display(); !strings.Contains(message, tc.wantError) {
				t.Errorf("error = %s, want it to mention %s", message, tc.wantError)
			}
		})
	}
}

// Model names contain dots, which viper splits by default.
func TestLoadKeepsDots(t *testing.T) {
	path := filepath.Join(t.TempDir(), "aigw.yaml")
	content := strings.Replace(localConfig(t), "claude-opus-5: claude-opus-5-5", "opus-5.5: claude-opus-5-5", 1)

	content = strings.Replace(content, "displayName: Claude Fable 5.2", "metadata: { promptCache: { short: 300 } }", 1)

	if writeErr := os.WriteFile(path, []byte(content), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	t.Setenv("AIGW_STATE_REDIS_ADDRESS", "from-env:1")

	loaded, loadErr := file.Load(path, os.LookupEnv)
	if loadErr != nil {
		t.Fatal(loadErr.Display())
	}

	if loaded.Aliases["opus-5.5"] != "claude-opus-5-5" {
		t.Errorf("aliases = %v", loaded.Aliases)
	}

	if _, kept := loaded.Models[0].Metadata["promptCache"]; !kept {
		t.Errorf("metadata = %v, want the keys as written", loaded.Models[0].Metadata)
	}

	if loaded.State.Redis.Address != "from-env:1" {
		t.Errorf("redis address = %q, want the one from the environment", loaded.State.Redis.Address)
	}
}
