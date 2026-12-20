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
		{name: "unknown key", old: "modelAccess:", new: "modelAcces:", wantError: "Did you mean `modelAccess`?"},
		{name: "unknown nested key", old: "reapInterval:", new: "reapIntervall:", wantError: "`reapIntervall` in line"},
		{name: "a value of the wrong kind is no unknown key", old: "development: true", new: "development: [1]", wantError: "doesn't understand"},
		{name: "a missing price", old: "input: 8,", new: "", wantError: "is incomplete"},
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

	content = strings.Replace(content, "\naliases:\n", "\naliases:\n  opus-long:\n    model: claude-opus-5-5\n    displayName: Opus for long sessions\n    metadata: { setupTool: { contextWindow: 1m } }\n", 1)
	content = strings.Replace(content, "metadata: { priority: 365 }", "metadata: { promptCache: { short: 300 } }", 1)

	if writeErr := os.WriteFile(path, []byte(content), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	t.Setenv("AIGW_STATE_REDIS_ADDRESS", "from-env:1")

	loaded, loadErr := file.Load(path, os.LookupEnv)
	if loadErr != nil {
		t.Fatal(loadErr.Display())
	}

	if loaded.Aliases["opus-5.5"].Model != "claude-opus-5-5" {
		t.Errorf("aliases = %v", loaded.Aliases)
	}

	if _, kept := loaded.Models[0].Metadata["promptCache"]; !kept {
		t.Errorf("metadata = %v, want the keys as written", loaded.Models[0].Metadata)
	}

	if listed := loaded.Aliases["opus-long"]; listed.Model != "claude-opus-5-5" || listed.DisplayName != "Opus for long sessions" || !listed.Listed() {
		t.Errorf("the alias with a block = %+v", listed)
	} else if nested, _ := listed.Metadata["setupTool"].(map[string]any); nested["contextWindow"] != "1m" {
		t.Errorf("metadata of the alias = %v, want the keys as written", listed.Metadata)
	}

	if loaded.Aliases["opus-5.5"].Listed() {
		t.Error("an alias that is only a name is listed")
	}

	if loaded.State.Redis.Address != "from-env:1" {
		t.Errorf("redis address = %q, want the one from the environment", loaded.State.Redis.Address)
	}
}

// An unknown key is named as written, with its line, its place and the
// key the person probably meant.
func TestUnknownKeys(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		content string
		want    []string
	}{
		{name: "one at the top", content: "development: true\nServr:\n  listen: \":1\"\n",
			want: []string{"has a key the gateway doesn't know: `Servr` in line 2.", "Did you mean `server`?"}},
		{name: "one below a key, far from every name", content: "server:\n  listen: \":1\"\n  frobnicate: 1\n",
			want: []string{"`frobnicate` in line 3, under `server`.", "The keys there are: "}},
		{name: "two, one of them in an entry of a list", content: "sever: {}\nmodels:\n  - name: a\n  - name: b\n    vendr: x\n",
			want: []string{"has 2 keys the gateway doesn't know.", "`sever` in line 1. Did you mean `server`?", "`vendr` in line 5, under `models[1]`. Did you mean `vendor`?"}},
		{name: "one in an entry of a map", content: "upstreams:\n  mine:\n    typ: mock\n",
			want: []string{"`typ` in line 3, under `upstreams.mine`.", "Did you mean `type`?"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, parseErr := file.Parse("aigw.yaml", []byte(tc.content), func(string) (string, bool) { return "", false })
			if parseErr == nil {
				t.Fatal("Parse succeeded, want an error")
			}

			if parseErr.Cause() != nil {
				t.Errorf("the error has the cause %v, which names the key a second time", parseErr.Cause())
			}

			message := parseErr.Display()
			for _, want := range tc.want {
				if !strings.Contains(message, want) {
					t.Errorf("the error lacks %q:\n%s", want, message)
				}
			}
		})
	}
}

func TestMissingFile(t *testing.T) {
	t.Parallel()

	_, loadErr := file.Load(filepath.Join(t.TempDir(), "nowhere.yaml"), func(string) (string, bool) { return "", false })
	if loadErr == nil || loadErr.Cause() != nil || len(loadErr.Advice()) != 1 || !strings.Contains(loadErr.Error(), "There is no configuration file") {
		t.Errorf("Load(a missing file) = %v with the advice %v, want one sentence and one advice", loadErr, loadErr.Advice())
	}
}
