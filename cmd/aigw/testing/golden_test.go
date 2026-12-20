// Package testing_test runs the commands and compares what they print with
// the files in testdata. `go test ./cmd/aigw/testing -update` writes them
// again.
package testing_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/zalando/go-keyring"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/internal/app"
	"github.com/spechtlabs/ai-gateway/pkg/identity/login"
	"github.com/spechtlabs/ai-gateway/pkg/mockprovider"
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
		"GET /.well-known/ai-gateway": v1alpha1.Discovery{},
		"GET /v1/models": map[string]any{"data": []map[string]string{
			{"id": "claude-opus-5-5", "display_name": "Claude Opus 5.5", "description": "For long and hard tasks."},
			{"id": "gpt-6.2-sol", "display_name": "GPT-6.2 Sol", "description": "OpenAI's flagship for coding."},
		}},
		"GET /api/v1/usage/summary": v1alpha1.UsageSummary{GroupBy: []string{"model"}, Items: []v1alpha1.UsageSummaryRow{
			{Key: map[string]string{"model": "claude-opus-5-5"}, Requests: 120, Errors: 2, CostMicros: 4_211_900},
			{Key: map[string]string{"model": "gpt-6.2-sol"}, Requests: 30, CostMicros: 130_050},
		}},
		"GET /api/v1/shadow/reports": v1alpha1.ShadowReportList{Items: []v1alpha1.ShadowReport{{
			Run:      v1alpha1.ShadowRun{ID: "run_1", Tag: "v2", SamplePercent: 10, StartedAt: started, EndsAt: started.Add(time.Hour)},
			Compared: 200, Identical: 197, Dropped: 1,
			Differences: []v1alpha1.ShadowDifference{{Type: "cost", Summary: "15 -> 18", Count: 3, Examples: []string{"019b76da-a800-7a1a-8000-0000000000a1", "019b76da-a800-7b1b-8000-0000000000b1"}}},
		}}},
	}

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if !strings.HasPrefix(request.URL.Path, "/.well-known/") && !slices.Contains(tokens(), request.Header.Get("Authorization")) {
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

// person is who the session of the tests belongs to.
const person = "eva@example.com"

// sessionToken is a token that lasts until 2100 and that nobody signed.
func sessionToken() string {
	encode := func(part string) string { return base64.RawURLEncoding.EncodeToString([]byte(part)) }

	return encode(`{"alg":"none"}`) + "." + encode(`{"email":"`+person+`","exp":4102444800}`) + ".unsigned"
}

// tokens are what the gateway of the tests accepts.
func tokens() []string {
	return []string{"Bearer test-token", "Bearer " + sessionToken()}
}

// memory is a keychain that forgets everything with the test.
type memory struct {
	mutex   sync.Mutex
	secrets map[string]string
}

var _ login.Keychain = (*memory)(nil)

func (memory *memory) Get(service, user string) (string, error) {
	memory.mutex.Lock()
	defer memory.mutex.Unlock()

	secret, kept := memory.secrets[service+"/"+user]
	if !kept {
		return "", keyring.ErrNotFound
	}

	return secret, nil
}

func (memory *memory) Set(service, user, secret string) error {
	memory.mutex.Lock()
	defer memory.mutex.Unlock()

	memory.secrets[service+"/"+user] = secret

	return nil
}

func (memory *memory) Delete(service, user string) error {
	memory.mutex.Lock()
	defer memory.mutex.Unlock()

	delete(memory.secrets, service+"/"+user)

	return nil
}

// world is the machine of one case: a home directory, an environment, and a
// keychain.
type world struct {
	home     string
	store    *login.Store
	variable map[string]string
}

// newWorld returns a machine whose person is signed in at the gateway, or
// not at all.
func newWorld(t *testing.T, gateway string, signedIn bool) *world {
	t.Helper()

	// macOS reaches its temporary directory through a link.
	home, resolveErr := filepath.EvalSymlinks(t.TempDir())
	if resolveErr != nil {
		t.Fatal(resolveErr)
	}

	made := &world{
		home:     home,
		store:    login.NewStore(filepath.Join(home, ".cache"), login.WithKeychain(&memory{secrets: map[string]string{}})),
		variable: map[string]string{"XDG_CONFIG_HOME": filepath.Join(home, ".config")},
	}

	if signedIn {
		session := &login.Session{Token: sessionToken(), Expiry: time.Unix(4102444800, 0), Gateway: gateway, Dashboard: gateway}
		if saveErr := made.store.Save(session); saveErr != nil {
			t.Fatal(saveErr)
		}
	}

	return made
}

// install makes the directories the programs make at their first start, and
// a settings file as a person keeps it.
func (world *world) install(t *testing.T) {
	t.Helper()

	for path, content := range map[string]string{
		".claude/settings.json": "{\n  \"theme\": \"dark\",\n  \"env\": {\n    \"EDITOR\": \"hx\"\n  }\n}\n",
		".codex/config.toml":    "# mine\nmodel_provider = \"openai\"\n\n[tui]\ntheme = \"dark\"\n",
	} {
		file := filepath.Join(world.home, path)
		if mkdirErr := os.MkdirAll(filepath.Dir(file), 0o700); mkdirErr != nil {
			t.Fatal(mkdirErr)
		}

		if writeErr := os.WriteFile(file, []byte(content), 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
}

// run executes aigw in the world and returns what it printed and its exit
// code.
func (world *world) run(t *testing.T, browser func(ctx context.Context, address string) error, args ...string) (string, int) {
	t.Helper()

	t.Setenv("HOME", world.home)

	printed := &bytes.Buffer{}
	root := commands.NewRoot(
		commands.WithApp(app.New(
			app.WithBuild(app.Build{Version: "1.2.3", Commit: "abcdef", Date: "2026-12-01"}),
			app.WithEnvironment(func(name string) (string, bool) {
				value, set := world.variable[name]

				return value, set
			}),
		)),
		commands.WithSessions(func() (*login.Store, humane.Error) { return world.store, nil }),
		commands.WithBrowser(browser),
	)
	root.SetArgs(args)
	root.SetIn(strings.NewReader(""))
	root.SetOut(printed)
	root.SetErr(printed)

	exit := support.ExitOK
	if failed, executeErr := root.ExecuteContextC(t.Context()); executeErr != nil {
		exit = support.DisplayError(printed, failed, executeErr)
	}

	return printed.String(), exit
}

// noBrowser stands for a machine on which nothing opens.
func noBrowser(context.Context, string) error {
	return humane.New("There is no browser.", "Open the address yourself.")
}

// scrub takes out of the output what differs from run to run: the home
// directory, the address of the test's gateway, the path of the test
// binary, and tokens.
func scrub(t *testing.T, output string, world *world, replacements ...string) string {
	t.Helper()

	program, programErr := os.Executable()
	if programErr != nil {
		t.Fatal(programErr)
	}

	replacements = append(replacements, world.home, "/home/eva", program, "/usr/local/bin/aigw", sessionToken(), "<token>")

	return strings.NewReplacer(replacements...).Replace(output)
}

func TestGolden(t *testing.T) {
	address := adminRole(t)
	t.Setenv("AIGW_TOKEN", "")
	t.Setenv("AIGW_ADMIN_URL", "")
	t.Setenv("AIGW_CONFIG", "")

	broken := filepath.Join(t.TempDir(), "broken.yaml")
	if writeErr := os.WriteFile(broken, []byte("development: true\nmodelAcces: { default: [all] }\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	cases := []struct {
		name string
		// signedOut is a machine without a session. The others are signed
		// in at the gateway of the test.
		signedOut bool
		// programs puts Claude Code and Codex on the machine.
		programs bool
		// noCodex leaves Codex away.
		noCodex bool
		// variables are set in the environment.
		variables map[string]string
		// before are commands that ran earlier on the machine.
		before   [][]string
		args     []string
		wantExit int
	}{
		{name: "help", args: []string{"--help"}},
		{name: "no-arguments", args: []string{}},
		{name: "version", args: []string{"version"}},
		{name: "migrate-help", args: []string{"migrate", "--help"}},
		{name: "migrate-status-help", args: []string{"migrate", "status", "--help"}},
		{name: "migrate-extra-argument", args: []string{"migrate", "status", "now"}, wantExit: 2},
		{name: "version-json", args: []string{"version", "-o", "json"}},
		{name: "unknown-output", args: []string{"version", "-o", "xml"}, wantExit: 2},
		{name: "unknown-command", args: []string{"frobnicate"}, wantExit: 2},
		{name: "unknown-command-close", args: []string{"logn"}, wantExit: 2},
		{name: "unknown-verb", args: []string{"models", "lst"}, wantExit: 2},
		{name: "unknown-flag", args: []string{"setup", "--dryrun"}, wantExit: 2},
		{name: "missing-argument", args: []string{"models", "explain"}, wantExit: 2},
		{name: "extra-argument", args: []string{"token", "please"}, wantExit: 2},
		{name: "dashboard-unknown-format", args: []string{"dashboard", "get", "--format", "kibana"}, wantExit: 2},

		{name: "config-validate", args: []string{"config", "validate", "--config", local}},
		{name: "config-validate-broken", args: []string{"config", "validate", "--config", broken}, wantExit: 1},
		{name: "config-validate-missing", args: []string{"config", "validate", "--config", "nowhere.yaml"}, wantExit: 1},
		{name: "config-diff-same", args: []string{"config", "diff", local, "--config", local}},

		{name: "models-help", args: []string{"models", "get", "--help"}},
		{name: "models-get", args: []string{"models", "get", "--config", local}},
		{name: "models-get-mine", args: []string{"models", "get"}},
		{name: "models-get-mine-json", args: []string{"models", "get", "gpt-6.2-sol", "-o", "json"}},
		{name: "models-get-mine-unknown", args: []string{"models", "get", "gpt-0"}, wantExit: 1},
		{name: "models-get-signed-out", signedOut: true, args: []string{"models", "get"}, wantExit: 1},
		{name: "models-explain", args: []string{"models", "explain", "gpt-6.1-sol", "--config", local}},
		{name: "models-explain-unknown", args: []string{"models", "explain", "gpt-0", "--config", local}, wantExit: 1},

		{name: "policy-check", args: []string{"policy", "check", policies}},

		{name: "usage-help", args: []string{"usage", "get", "--help"}},
		{name: "usage-get", args: []string{"usage", "get", "--since", "7d"}},
		{name: "usage-get-since-unknown", args: []string{"usage", "get", "--since", "lately"}, wantExit: 2},
		{name: "usage-get-signed-out", signedOut: true, args: []string{"usage", "get"}, wantExit: 1},
		{name: "usage-get-unreachable", args: []string{"usage", "get", "--address", "127.0.0.1:1"}, wantExit: 1},

		{name: "shadow-start-nothing", args: []string{"shadow", "start"}, wantExit: 2},
		{name: "shadow-report", args: []string{"shadow", "report", "--address", address}},
		{name: "shadow-report-json", args: []string{"shadow", "report", "--address", address, "-o", "json"}},
		{name: "shadow-report-fails", args: []string{"shadow", "report", "--address", address, "--fail-on-diff"}, wantExit: 1},
		{name: "shadow-report-accepts", args: []string{"shadow", "report", "--address", address, "--fail-on-diff", "--accept", "cost"}},
		{name: "shadow-report-no-address", signedOut: true, args: []string{"shadow", "report"}, wantExit: 1},

		{name: "login-help", args: []string{"login", "--help"}},
		{name: "login-nowhere", signedOut: true, args: []string{"login"}, wantExit: 2},
		{name: "login-unreachable", signedOut: true, args: []string{"login", "127.0.0.1:1"}, wantExit: 1},
		{name: "login-no-sign-in", signedOut: true, args: []string{"login", address}, wantExit: 1},
		{name: "logout-help", args: []string{"logout", "--help"}},
		{name: "logout", args: []string{"logout"}},
		{name: "token-help", args: []string{"token", "--help"}},
		{name: "token", args: []string{"token"}},
		{name: "token-json", args: []string{"token", "-o", "json"}},
		{name: "token-signed-out", signedOut: true, args: []string{"token"}, wantExit: 1},
		{name: "token-after-logout", before: [][]string{{"logout"}}, args: []string{"token"}, wantExit: 1},

		{name: "setup-help", args: []string{"setup", "--help"}},
		{name: "setup-unknown", args: []string{"setup", "cursor"}, wantExit: 2},
		{name: "setup-signed-out", signedOut: true, programs: true, args: []string{"setup"}, wantExit: 1},
		{name: "setup-no-programs", args: []string{"setup"}, wantExit: 1},
		{name: "setup-dry-run", programs: true, args: []string{"setup", "--dry-run"}},
		{name: "setup-dry-run-signed-out", signedOut: true, programs: true, args: []string{"setup", "--dry-run", "--gateway", "https://ai.example.com", "claude-code"}},
		{name: "policy-eval-help", args: []string{"policy", "eval", "--help"}},
		{name: "policy-test-help", args: []string{"policy", "test", "--help"}},
		{name: "setup-print-is-dry-run", programs: true, args: []string{"setup", "codex", "--print"}},
		{name: "setup", programs: true, args: []string{"setup"}},
		{name: "setup-json", programs: true, args: []string{"setup", "claude-code", "-o", "json"}},
		{name: "setup-again", programs: true, before: [][]string{{"setup"}}, args: []string{"setup"}},
		{name: "setup-named-before-first-start", args: []string{"setup", "codex"}},
		{name: "setup-key-in-the-way", programs: true, variables: map[string]string{"ANTHROPIC_API_KEY": "sk-old"}, args: []string{"setup", "claude-code"}},
		{name: "setup-remove", programs: true, before: [][]string{{"setup"}}, args: []string{"setup", "--remove"}},
		{name: "setup-remove-created", before: [][]string{{"setup", "codex"}}, args: []string{"setup", "codex", "--remove"}},
		{name: "setup-remove-nothing", programs: true, args: []string{"setup", "--remove"}},
		{name: "setup-remove-dry-run", programs: true, before: [][]string{{"setup"}}, args: []string{"setup", "--remove", "--dry-run"}},

		{name: "status-help", args: []string{"status", "--help"}},
		{name: "status-signed-out", signedOut: true, programs: true, args: []string{"status"}, wantExit: 1},
		{name: "status-not-connected", programs: true, args: []string{"status"}, wantExit: 1},
		{name: "status-connected", programs: true, noCodex: true, before: [][]string{{"setup"}}, args: []string{"status"}},
		{name: "status-connected-with-warning", programs: true, before: [][]string{{"setup"}}, args: []string{"status"}, wantExit: 1},
		{name: "status-connected-json", programs: true, before: [][]string{{"setup", "claude-code"}}, args: []string{"status", "-o", "json"}, wantExit: 1},
		{name: "status-outdated", programs: true, before: [][]string{{"setup", "--other-models=false"}}, args: []string{"status"}, wantExit: 1},
		{name: "status-unreachable", programs: true, before: [][]string{{"setup"}}, args: []string{"status", "--gateway", "http://127.0.0.1:1"}, wantExit: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			machine := newWorld(t, address, !tc.signedOut)
			if tc.programs {
				machine.install(t)
			}

			if tc.noCodex {
				_ = os.RemoveAll(filepath.Join(machine.home, ".codex"))
			}

			maps.Copy(machine.variable, tc.variables)

			for _, earlier := range tc.before {
				if output, exit := machine.run(t, noBrowser, earlier...); exit != support.ExitOK {
					t.Fatalf("aigw %s failed:\n%s", strings.Join(earlier, " "), output)
				}
			}

			output, exit := machine.run(t, noBrowser, tc.args...)
			if exit != tc.wantExit {
				t.Errorf("exit code = %d, want %d:\n%s", exit, tc.wantExit, output)
			}

			compare(t, tc.name, scrub(t, output, machine, broken, "broken.yaml", address, "http://gateway.test", strings.TrimPrefix(address, "http://"), "gateway.test"))
		})
	}
}

// TestGoldenLogin signs in at the mock issuer through a gateway that names
// it. The sign-in listens on a fixed port, so the cases run one by one.
func TestGoldenLogin(t *testing.T) {
	t.Setenv("AIGW_CONFIG", "")

	listener := httptest.NewUnstartedServer(nil)
	issuerAddress := "http://" + listener.Listener.Addr().String()

	issuer, newErr := mockprovider.New(issuerAddress)
	if newErr != nil {
		t.Fatal(newErr)
	}

	listener.Config.Handler = issuer.Handler()
	listener.Start()
	t.Cleanup(listener.Close)

	gateway := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_ = json.NewEncoder(writer).Encode(v1alpha1.Discovery{
			Gateway: "http://" + request.Host, Dashboard: "http://" + request.Host,
			SignIn: &v1alpha1.DiscoverySignIn{Issuer: issuerAddress, ClientID: mockprovider.Audience, Scopes: []string{"openid", "email"}, Token: "id"},
		})
	}))
	t.Cleanup(gateway.Close)

	// visit is a browser that signs in at once.
	visit := func(ctx context.Context, target string) error {
		request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
		if requestErr != nil {
			return requestErr
		}

		response, getErr := http.DefaultClient.Do(request)
		if getErr != nil {
			return getErr
		}

		return response.Body.Close()
	}

	// stuck is a machine whose browser doesn't open. The person opens the
	// address by hand, which is what the test does after the failure.
	stuck := func(ctx context.Context, target string) error {
		go func() { _ = visit(ctx, target) }()

		return humane.New("There is no browser.", "Open the address yourself.")
	}

	cases := []struct {
		name    string
		browser func(ctx context.Context, address string) error
		before  [][]string
		args    []string
	}{
		{name: "login", browser: visit, args: []string{"login", gateway.URL}},
		{name: "login-json", browser: visit, args: []string{"login", gateway.URL, "-o", "json"}},
		{name: "login-browser-fails", browser: stuck, args: []string{"login", gateway.URL}},
		{name: "login-again-without-address", browser: visit, before: [][]string{{"login", gateway.URL}}, args: []string{"login"}},
		{name: "login-then-token", browser: visit, before: [][]string{{"login", gateway.URL}}, args: []string{"token", "-o", "json"}},
	}

	// The addresses of a sign-in carry random values.
	random := regexp.MustCompile(`(state|code_challenge|nonce)=[^&\s]+`)
	expiry := regexp.MustCompile(`"expiresAt": "[^"]+"`)
	secret := regexp.MustCompile(`"token": "[^"]+"`)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			machine := newWorld(t, "", false)

			for _, earlier := range tc.before {
				if output, exit := machine.run(t, tc.browser, earlier...); exit != support.ExitOK {
					if strings.Contains(output, "can't be received") {
						t.Skip("the port of the sign-in is taken on this machine")
					}

					t.Fatalf("aigw %s failed:\n%s", strings.Join(earlier, " "), output)
				}
			}

			output, exit := machine.run(t, tc.browser, tc.args...)
			if strings.Contains(output, "can't be received") {
				t.Skip("the port of the sign-in is taken on this machine")
			}

			if exit != support.ExitOK {
				t.Errorf("exit code = %d:\n%s", exit, output)
			}

			output = scrub(t, output, machine, issuerAddress, "https://login.example.com", gateway.URL, "http://gateway.test")
			output = random.ReplaceAllString(output, "$1=<random>")
			output = expiry.ReplaceAllString(output, `"expiresAt": "<time>"`)
			output = secret.ReplaceAllString(output, `"token": "<token>"`)

			compare(t, tc.name, output)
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
