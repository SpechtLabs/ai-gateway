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
		{name: "unknown key", old: "budgets:", new: "budgts:", wantError: "Did you mean `budgets`?"},
		{name: "a key that became a policy", old: "budgets:", new: "routes: []\nbudgets:", wantError: "`routes` in line"},
		{name: "unknown nested key", old: "reapInterval:", new: "reapIntervall:", wantError: "`reapIntervall` in line"},
		{name: "a value of the wrong kind is no unknown key", old: "development: true", new: "development: [1]", wantError: "doesn't understand"},
		{name: "a missing price", old: "input: 8,", new: "", wantError: "is incomplete"},
		{name: "a mock in production", old: "development: true", new: "development: false", wantError: "Remove the mock upstream"},
		{name: "an unknown retention", old: "retention: none", new: "retention: zero", wantError: `"zero"`},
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
	content := strings.Replace(localConfig(t), "metadata: { priority: 365 }", "metadata: { promptCache: { short: 300 }, \"sonnet-5.5\": 1 }", 1)

	if writeErr := os.WriteFile(path, []byte(content), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	t.Setenv("AIGW_STATE_REDIS_ADDRESS", "from-env:1")

	loaded, loadErr := file.Load(path, os.LookupEnv)
	if loadErr != nil {
		t.Fatal(loadErr.Display())
	}

	if _, kept := loaded.Models[0].Metadata["sonnet-5.5"]; !kept {
		t.Errorf("metadata = %v, want the key with its dot", loaded.Models[0].Metadata)
	}

	if _, kept := loaded.Models[0].Metadata["promptCache"]; !kept {
		t.Errorf("metadata = %v, want the keys as written", loaded.Models[0].Metadata)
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
		{name: "groups of models, which the rules name now", content: "modelGroups:\n  general: [\"*\"]\nrestrictedModelGroups: [fable]\n",
			want: []string{"`modelGroups` in line 1. The gateway has no groups of models anymore.", "`restrictedModelGroups` in line 3.", "`models(reason: ..., names: [...], except: [...])`"}},
		{name: "groups of MCP servers, which the rules name now", content: "mcp:\n  groups:\n    common: [docs]\n  restrictedGroups: [common]\n",
			want: []string{"`groups` in line 2, under `mcp`. The gateway has no groups of MCP servers anymore.", "`restrictedGroups` in line 4, under `mcp`.", "`servers(reason: ..., names: [...], except: [...])`"}},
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
