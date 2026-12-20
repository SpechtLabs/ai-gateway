package support

import (
	"bufio"
	"context"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"
)

// handBackTimeout bounds the request that hands a pasted address to the
// waiting sign-in, which listens on this machine.
const handBackTimeout = 10 * time.Second

// Browser shows a person the address of a sign-in. It always prints the
// address, because the browser may open on another screen, or not at all.
type Browser struct {
	// Open opens an address in the browser.
	Open func(ctx context.Context, address string) error

	// Skip is set for a machine without a browser. The person opens the
	// address elsewhere and pastes where the browser ended up.
	Skip bool

	// Callback is where the browser ends up after the sign-in.
	Callback string
}

// Show prints the address and opens it. It never fails: a browser that
// doesn't open is no reason to give up, the person can open the address.
func (browser Browser) Show(cmd *cobra.Command) func(ctx context.Context, address string) error {
	return func(ctx context.Context, address string) error {
		if browser.Skip {
			Note(cmd, "Open this address in a browser to sign in:\n\n  "+address+"\n\n"+
				"After the sign-in, the browser goes to "+browser.Callback+".\n"+
				"If the browser runs on another machine, that page can't load there. Copy its\n"+
				"address from the browser's address bar, paste it here, and press Enter.")

			go browser.handBack(ctx, cmd)

			return nil
		}

		Note(cmd, "Opening your browser to sign in. If it doesn't open, go to this address yourself:\n\n  "+address+"\n\n"+
			"Waiting for you to finish in the browser. Ctrl-C stops.")

		if openErr := browser.Open(ctx, address); openErr != nil {
			Note(cmd, "The browser didn't open. Go to the address above yourself, or run `aigw login --no-browser` on a machine without a browser.")
		}

		return nil
	}
}

// handBack reads the address the person pastes and gives its answer to the
// waiting sign-in, as the browser would have. It ends with the first
// address that fits, or when the input ends. A read of the terminal can't
// be interrupted, so it may outlive the sign-in until the process exits.
func (browser Browser) handBack(ctx context.Context, cmd *cobra.Command) {
	lines := bufio.NewScanner(cmd.InOrStdin())

	for lines.Scan() {
		pasted, parseErr := url.Parse(strings.TrimSpace(lines.Text()))
		if parseErr != nil || pasted.Query().Get("state") == "" {
			Note(cmd, "That isn't the address the browser ended up at. It starts with "+browser.Callback+"?")

			continue
		}

		browser.deliver(ctx, cmd, pasted.RawQuery)

		return
	}
}

// deliver calls the waiting sign-in with the answer of the issuer.
func (browser Browser) deliver(ctx context.Context, cmd *cobra.Command, answer string) {
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, browser.Callback+"?"+answer, http.NoBody)
	if requestErr != nil {
		return
	}

	response, sendErr := (&http.Client{Timeout: handBackTimeout}).Do(request)
	if sendErr != nil {
		Note(cmd, "The sign-in on this machine didn't take the address. Run `aigw login --no-browser` again.")

		return
	}

	_ = response.Body.Close()
}

// OpenBrowser shows an address in the default browser of the desktop.
func OpenBrowser(ctx context.Context, address string) error { //nolint:golint-sl,nolintlint // login.SignIn takes this signature.
	program := "xdg-open"
	if runtime.GOOS == "darwin" {
		program = "open"
	}

	//nolint:gosec // The address comes from the issuer the user chose.
	if runErr := exec.CommandContext(ctx, program, address).Run(); runErr != nil {
		return humane.Wrap(runErr, "`"+program+"` failed.", "Open the address yourself.")
	}

	return nil
}
