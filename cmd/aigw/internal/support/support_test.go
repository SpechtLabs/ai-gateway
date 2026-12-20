package support_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
	"github.com/spechtlabs/ai-gateway/pkg/identity/login"
)

// tree returns a small command tree with the rules of aigw.
func tree() *cobra.Command {
	root := support.Structural(&cobra.Command{Use: "aigw", SilenceErrors: true, SilenceUsage: true})
	support.AddGlobalFlags(root)
	root.SetFlagErrorFunc(support.FlagError)

	since := support.Span(0)
	show := &cobra.Command{Use: "show <thing>", Example: "  aigw things show one", Args: support.Args(1, 1, "the name of a thing"), RunE: func(*cobra.Command, []string) error { return nil }}
	show.Flags().Var(&since, "since", "how far to look back")
	show.Flags().Bool("dry-run", false, "change nothing")

	things := support.Structural(&cobra.Command{Use: "things"})
	things.AddCommand(show, &cobra.Command{Use: "clear", Args: support.NoArgs, RunE: func(*cobra.Command, []string) error { return nil }})
	root.AddCommand(things)

	return root
}

func TestUsageErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		args []string
		want []string
	}{
		{name: "an unknown command close to a real one", args: []string{"thing"}, want: []string{"Error: `aigw` has no command \"thing\".", "Did you mean `aigw things`?", "Run `aigw --help` for the list."}},
		{name: "an unknown verb far from every real one", args: []string{"things", "frobnicate"}, want: []string{"`aigw things` has no command \"frobnicate\".", "Run `aigw things --help` for the list."}},
		{name: "a missing argument", args: []string{"things", "show"}, want: []string{"`aigw things show` needs the name of a thing.", "Usage: aigw things show <thing> [flags]", "For example: `aigw things show one`"}},
		{name: "one argument too many", args: []string{"things", "show", "one", "two"}, want: []string{"takes the name of a thing and nothing else, and got \"two\" too."}},
		{name: "an argument where none belongs", args: []string{"things", "clear", "all"}, want: []string{"`aigw things clear` takes no argument, and got \"all\"."}},
		{name: "an unknown flag close to a real one", args: []string{"things", "show", "one", "--dryrun"}, want: []string{"`aigw things show` has no flag `--dryrun`.", "Did you mean `--dry-run`?"}},
		{name: "an unknown flag that starts a real one", args: []string{"things", "show", "one", "--out"}, want: []string{"Did you mean `--output`?"}},
		{name: "an unknown flag far from every real one", args: []string{"things", "show", "one", "--zzz"}, want: []string{"has no flag `--zzz`.", "Run `aigw things show --help` for more."}},
		{name: "a flag without its value", args: []string{"things", "show", "one", "--since"}, want: []string{"Flag needs an argument: --since.", "Run `aigw things show --help` for more."}},
		{name: "a value the flag explains itself", args: []string{"things", "show", "one", "--since", "lately"}, want: []string{"Error: \"lately\" is no length of time.", "`7d` for days"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := tree()
			root.SetArgs(tc.args)
			root.SetOut(&bytes.Buffer{})
			root.SetErr(&bytes.Buffer{})

			failed, executeErr := root.ExecuteContextC(t.Context())
			if executeErr == nil {
				t.Fatal("the command succeeded")
			}

			shown := &bytes.Buffer{}
			if exit := support.DisplayError(shown, failed, executeErr); exit != support.ExitUsage {
				t.Errorf("exit code = %d, want %d", exit, support.ExitUsage)
			}

			for _, want := range tc.want {
				if !strings.Contains(shown.String(), want) {
					t.Errorf("no %q in\n%s", want, shown)
				}
			}

			if strings.Count(shown.String(), "\n  - ") == 0 {
				t.Errorf("the error has no advice:\n%s", shown)
			}
		})
	}
}

func TestDisplayError(t *testing.T) {
	t.Parallel()

	refused := errors.New("connect: connection refused")
	dial := fmt.Errorf("dial tcp 127.0.0.1:1: %w", refused)
	get := fmt.Errorf("Get \"http://127.0.0.1:1/v1/models\": %w", dial)

	cases := []struct {
		name string
		err  error
		want string
		exit int
	}{
		{name: "a problem with advice", err: humane.New("It broke.", "Mend it.", "Or buy a new one."), exit: 1,
			want: "Error: It broke.\n  - Mend it.\n  - Or buy a new one.\n"},
		{name: "causes that repeat each other are shown once", err: humane.Wrap(get, "The gateway didn't answer.", "Check the network."), exit: 1,
			want: "Error: The gateway didn't answer.\n  - Check the network.\n  because: Get \"http://127.0.0.1:1/v1/models\": dial tcp 127.0.0.1:1: connect: connection refused\n"},
		{name: "every layer keeps its own advice", err: humane.Wrap(humane.Wrap(refused, "The file is missing.", "Check the path."), "The configuration can't be read.", "Pass `--config`."), exit: 1,
			want: "Error: The configuration can't be read.\n  - Pass `--config`.\n  because: The file is missing.\n  - Check the path.\n  because: connect: connection refused\n"},
		{name: "what a library says becomes a sentence with a way out", err: errors.New("something odd"), exit: 2,
			want: "Error: Something odd.\n  - Run `aigw --help` for the flags and an example.\n"},
		{name: "a usage error", err: support.Usage("That flag is unknown.", "Use another."), exit: 2, want: "Error: That flag is unknown.\n  - Use another.\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			shown := &bytes.Buffer{}
			if exit := support.DisplayError(shown, tree(), tc.err); exit != tc.exit || shown.String() != tc.want {
				t.Errorf("exit %d, printed\n%s\nwant exit %d and\n%s", exit, shown, tc.exit, tc.want)
			}
		})
	}
}

func TestParseSpan(t *testing.T) {
	t.Parallel()

	cases := []struct {
		text  string
		want  time.Duration
		fails bool
	}{
		{text: "7d", want: 7 * 24 * time.Hour},
		{text: "2w", want: 14 * 24 * time.Hour},
		{text: "1w2d", want: 9 * 24 * time.Hour},
		{text: "1d12h", want: 36 * time.Hour},
		{text: "0.5d", want: 12 * time.Hour},
		{text: "36h", want: 36 * time.Hour},
		{text: "90m", want: 90 * time.Minute},
		{text: " 7d ", want: 7 * 24 * time.Hour},
		{text: "", fails: true},
		{text: "7", fails: true},
		{text: "d", fails: true},
		{text: "lately", fails: true},
		{text: "-1d", fails: true},
		{text: "0h", fails: true},
	}

	for _, tc := range cases {
		got, parseErr := support.ParseSpan(tc.text)
		if (parseErr != nil) != tc.fails || got != tc.want {
			t.Errorf("ParseSpan(%q) = %v, %v, want %v, fails %t", tc.text, got, parseErr, tc.want, tc.fails)
		}

		if parseErr != nil && (len(parseErr.Advice()) == 0 || !support.IsUsage(parseErr)) {
			t.Errorf("ParseSpan(%q) fails without advice, or not as a usage error", tc.text)
		}
	}
}

func TestIdentify(t *testing.T) {
	t.Parallel()

	token := func(claims string) string {
		return "e30." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".x"
	}

	cases := []struct {
		name    string
		token   string
		want    string
		expires int64
	}{
		{name: "an address", token: token(`{"email":"eva@example.com","name":"Eva Example","sub":"1","exp":4102444800}`), want: "eva@example.com", expires: 4102444800},
		{name: "a user name where there is no address", token: token(`{"preferred_username":"eva","sub":"1"}`), want: "eva"},
		{name: "the subject as the last resort", token: token(`{"sub":"1"}`), want: "1"},
		{name: "no JWT", token: "opaque"},
		{name: "a broken payload", token: "a.!!.c"},
	}

	for _, tc := range cases {
		got := support.Identify(tc.token)
		if got.Name != tc.want || tc.expires != 0 && got.Expires.Unix() != tc.expires || tc.expires == 0 && !got.Expires.IsZero() {
			t.Errorf("%s: Identify() = %+v", tc.name, got)
		}
	}
}

// TestBrowser checks that the address is always printed, that a browser
// that fails doesn't end the sign-in, and that a pasted address reaches the
// waiting sign-in on a machine without a browser.
func TestBrowser(t *testing.T) {
	t.Parallel()

	const address = "https://login.example.com/authorize?state=abc"

	cases := []struct {
		name    string
		skip    bool
		fails   bool
		typed   string
		want    []string
		arrives string
	}{
		{name: "the browser opens", want: []string{address, "Waiting for you"}},
		{name: "the browser doesn't open", fails: true, want: []string{address, "The browser didn't open."}},
		{name: "no browser, and the person pastes the address", skip: true, typed: "nonsense\nhttp://localhost:8765/callback?code=42&state=abc\n",
			want: []string{address, "paste it here", "That isn't the address"}, arrives: "code=42&state=abc"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			arrived := make(chan string, 1)
			waiting := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) { arrived <- request.URL.RawQuery }))
			t.Cleanup(waiting.Close)

			opened := ""
			browser := support.Browser{Skip: tc.skip, Callback: waiting.URL + "/callback", Open: func(_ context.Context, target string) error {
				opened = target
				if tc.fails {
					return errors.New("no display")
				}

				return nil
			}}

			printed := &lockedBuffer{}
			cmd := &cobra.Command{Use: "login"}
			cmd.SetErr(printed)
			cmd.SetIn(strings.NewReader(tc.typed))

			if showErr := browser.Show(cmd)(t.Context(), address); showErr != nil {
				t.Fatalf("Show() = %v, and a sign-in must go on", showErr)
			}

			if tc.skip == (opened != "") {
				t.Errorf("the browser opened %q, skip is %t", opened, tc.skip)
			}

			if tc.arrives != "" {
				select {
				case query := <-arrived:
					if query != tc.arrives {
						t.Errorf("the sign-in got %q, want %q", query, tc.arrives)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("the pasted address never reached the sign-in")
				}
			}

			for _, want := range tc.want {
				if !strings.Contains(printed.String(), want) {
					t.Errorf("no %q in\n%s", want, printed.String())
				}
			}
		})
	}
}

// The default of a flag shows in its help, written as a person would.
func TestSpanString(t *testing.T) {
	t.Parallel()

	cases := map[time.Duration]string{
		0:                             "",
		time.Hour:                     "1h",
		90 * time.Minute:              "1h30m",
		45 * time.Second:              "45s",
		30 * time.Minute:              "30m",
		7 * 24 * time.Hour:            "7d",
		36 * time.Hour:                "36h",
		time.Hour + 30*time.Second:    "1h0m30s",
		500 * time.Millisecond:        "500ms",
		2*time.Minute + 5*time.Second: "2m5s",
	}

	for length, want := range cases {
		span := support.Span(length)
		if got := span.String(); got != want {
			t.Errorf("Span(%v).String() = %q, want %q", length, got, want)
		}

		if want == "" {
			continue
		}

		if back, parseErr := support.ParseSpan(want); parseErr != nil || back != length {
			t.Errorf("ParseSpan(%q) = %v, %v, want %v", want, back, parseErr, length)
		}
	}
}

// A program keeps the output of `aigw token` for a while. That while has to
// be shorter than what is left of the token in the worst case, or the
// program sends a token that has ended.
func TestKeptTokenOutlivesItsCache(t *testing.T) {
	t.Parallel()

	if setup.TokenLifetime >= login.FreshFor {
		t.Errorf("the programs keep a token for %s, and `aigw token` only promises %s", setup.TokenLifetime, login.FreshFor)
	}

	written, _, applyErr := setup.ClaudeCode{}.Apply(nil, setup.Plan{Gateway: "https://ai.example.com", Program: "/opt/aigw"}, setup.Record{})
	if want := fmt.Sprintf(`"CLAUDE_CODE_API_KEY_HELPER_TTL_MS": "%d"`, setup.TokenLifetime.Milliseconds()); applyErr != nil || !strings.Contains(string(written), want) {
		t.Errorf("Claude Code's settings lack %s:\n%s", want, written)
	}
}
