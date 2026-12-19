// Package testing_test runs the commands and compares what they print with
// the files in testdata. `go test ./cmd/aigw/testing -update` writes them
// again.
package testing_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/internal/app"
)

var update = flag.Bool("update", false, "write the golden files again") //nolint:gochecknoglobals // A test flag.

const (
	local    = "../../../deploy/local/aigw.yaml"
	policies = "../../../deploy/local/policies"
)

// adminRole answers like the admin role, with fixed numbers.
func adminRole(t *testing.T) string {
	t.Helper()

	started := time.Date(2026, time.December, 1, 8, 0, 0, 0, time.UTC)
	answers := map[string]any{
		"GET /api/v1/shadow/reports": v1alpha1.ShadowReportList{Items: []v1alpha1.ShadowReport{{
			Run:      v1alpha1.ShadowRun{ID: "run_1", Tag: "v2", SamplePercent: 10, StartedAt: started, EndsAt: started.Add(time.Hour)},
			Compared: 200, Identical: 197, Dropped: 1,
			Differences: []v1alpha1.ShadowDifference{{Type: "cost", Summary: "15 -> 18", Count: 3, Examples: []string{"req_a", "req_b"}}},
		}}},
	}

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer test-token" {
			writer.WriteHeader(http.StatusUnauthorized)

			return
		}

		answer, known := answers[request.Method+" "+request.URL.Path]
		if !known {
			writer.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(writer).Encode(v1alpha1.Error{Message: "There is no " + request.URL.Path + ".", Advice: []string{"Check the address."}})

			return
		}

		_ = json.NewEncoder(writer).Encode(answer)
	}))
	t.Cleanup(server.Close)

	return server.URL
}

func TestGolden(t *testing.T) {
	address := adminRole(t)
	t.Setenv("AIGW_TOKEN", "test-token")
	t.Setenv("AIGW_ADMIN_URL", "")
	t.Setenv("AIGW_CONFIG", "")

	// `aigw setup` must not find the files of whoever runs the tests.
	t.Setenv("HOME", "/nonexistent/home")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")

	broken := filepath.Join(t.TempDir(), "broken.yaml")
	if writeErr := os.WriteFile(broken, []byte("development: true\nmodelAcces: { default: [all] }\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	cases := []struct {
		name     string
		args     []string
		wantExit int
	}{
		{name: "help", args: []string{"--help"}},
		{name: "version", args: []string{"version"}},
		{name: "version-json", args: []string{"version", "-o", "json"}},
		{name: "unknown-output", args: []string{"version", "-o", "xml"}, wantExit: 1},
		{name: "unknown-command", args: []string{"frobnicate"}, wantExit: 1},
		{name: "dashboard-unknown-format", args: []string{"dashboard", "get", "--format", "kibana"}, wantExit: 1},

		{name: "config-validate", args: []string{"config", "validate", "--config", local}},
		{name: "config-validate-broken", args: []string{"config", "validate", "--config", broken}, wantExit: 1},
		{name: "config-validate-missing", args: []string{"config", "validate", "--config", "nowhere.yaml"}, wantExit: 1},
		{name: "config-diff-same", args: []string{"config", "diff", local, "--config", local}},

		{name: "models-get", args: []string{"models", "get", "--config", local}},
		{name: "models-explain", args: []string{"models", "explain", "gpt-6.1-sol", "--config", local}},
		{name: "models-explain-unknown", args: []string{"models", "explain", "gpt-0", "--config", local}, wantExit: 1},

		{name: "policy-check", args: []string{"policy", "check", policies}},

		{name: "shadow-report", args: []string{"shadow", "report", "--address", address}},
		{name: "shadow-report-json", args: []string{"shadow", "report", "--address", address, "-o", "json"}},
		{name: "shadow-report-fails", args: []string{"shadow", "report", "--address", address, "--fail-on-diff"}, wantExit: 1},
		{name: "shadow-report-accepts", args: []string{"shadow", "report", "--address", address, "--fail-on-diff", "--accept", "cost"}},
		{name: "shadow-report-no-address", args: []string{"shadow", "report"}, wantExit: 1},

		{name: "setup-help", args: []string{"setup", "--help"}},
		{name: "setup-unknown", args: []string{"setup", "cursor"}, wantExit: 1},
		{name: "setup-remove-nothing", args: []string{"setup", "--remove"}},
		{name: "login-help", args: []string{"login", "--help"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			printed := &bytes.Buffer{}
			root := commands.NewRoot(commands.WithApp(app.New(
				app.WithBuild(app.Build{Version: "1.2.3", Commit: "abcdef", Date: "2026-12-01"}),
				app.WithEnvironment(func(string) (string, bool) { return "", false }),
			)))
			root.SetArgs(tc.args)
			root.SetOut(printed)
			root.SetErr(printed)

			exit := support.ExitOK
			if executeErr := root.ExecuteContext(t.Context()); executeErr != nil {
				exit = support.DisplayError(printed, executeErr)
			}

			if exit != tc.wantExit {
				t.Errorf("exit code = %d, want %d:\n%s", exit, tc.wantExit, printed)
			}

			compare(t, tc.name, strings.ReplaceAll(printed.String(), broken, "broken.yaml"))
		})
	}
}

func compare(t *testing.T, name, got string) {
	t.Helper()

	path := filepath.Join("testdata", name+".golden")
	if *update {
		if writeErr := os.WriteFile(path, []byte(got), 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}

	want, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}

	if got != string(want) {
		t.Errorf("printed\n%s\nwant\n%s", got, want)
	}
}
