package mcp

import (
	"context"
	"fmt"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// started is what `aigw mcp connect --no-wait` prints for a program.
type started struct {
	Server    string    `json:"server"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func newConnectCommand(opts *options) *cobra.Command {
	var noBrowser, noWait bool

	cmd := &cobra.Command{
		Use:   "connect <server>",
		Short: "Connect your own account at an MCP server",
		Long: "Connect your own account at an MCP server.\n\n" +
			"The command prints the address of the server's sign-in page and opens it in\n" +
			"your browser. There you sign in to the server and allow the gateway. The page\n" +
			"then comes back to the gateway's web UI, which asks you to sign in if you\n" +
			"aren't: a sign-in only counts in the browser of the person who started it.\n\n" +
			"The address works once and for ten minutes. The command waits until the\n" +
			"gateway has your sign-in, and says so. Ctrl-C stops the waiting, not the\n" +
			"sign-in: finish in the browser and it still counts.\n\n" +
			"`--no-browser` only prints the address, for a machine without a browser: open\n" +
			"it on another one. `--no-wait` returns at once, for a script.",
		Example: "  aigw mcp connect github\n" +
			"  aigw mcp connect github --no-browser\n" +
			"  aigw mcp connect github --no-wait --output json",
		Args: support.Args(1, 1, "the name of one server, from `aigw mcp list`"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runConnect(cmd, opts, args[0], noBrowser, noWait)
		},
	}

	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "print the address without opening a browser")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "return once the address is printed")

	return cmd
}

func runConnect(cmd *cobra.Command, opts *options, key string, noBrowser, noWait bool) error {
	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	begun := time.Now()

	start, startErr := client.ConnectToolServer(cmd.Context(), key)
	if startErr != nil {
		return startErr
	}

	if noWait {
		if emitErr := support.Emit(cmd, started{Server: key, URL: start.URL, ExpiresAt: start.ExpiresAt}, start.URL); emitErr != nil {
			return emitErr
		}

		return nil
	}

	support.Note(cmd, "Sign in at "+key+" and allow the gateway, at this address:\n\n  "+start.URL+"\n\n"+
		"It works once and for ten minutes. Waiting for you to finish in the browser. Ctrl-C stops the waiting.")

	if !noBrowser && opts.browser(cmd.Context(), start.URL) != nil {
		support.Note(cmd, "The browser didn't open. Go to the address above yourself.")
	}

	// The gateway takes no answer after the link has ended.
	waiting, cancel := context.WithDeadline(cmd.Context(), start.ExpiresAt)
	defer cancel()

	// The clocks of this machine and of the gateway may differ a little.
	server, waitErr := client.AwaitToolServer(waiting, key, begun.Add(-time.Minute), opts.pause)
	if waitErr != nil {
		return waitErr
	}

	if server.Status != v1alpha1.ToolServerConnected || server.ConnectedAt == nil || !server.ConnectedAt.After(begun.Add(-time.Minute)) {
		if cmd.Context().Err() != nil {
			return humane.New("Stopped waiting. Nothing is connected yet.", "Finish in the browser and check with `aigw mcp list`, or run `aigw mcp connect "+key+"` again.")
		}

		return humane.New("The sign-in link ended before the gateway got your sign-in. Nothing was connected.",
			"Run `aigw mcp connect "+key+"` again and finish within ten minutes.",
			"The page in the browser says what went wrong, if you got that far.")
	}

	if emitErr := support.Emit(cmd, server, fmt.Sprintf("Connected %s. Your coding agent can use it now: ask it again.", key)); emitErr != nil {
		return emitErr
	}

	return nil
}
