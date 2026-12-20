// Command aigw is an AI gateway: one endpoint for many providers, with
// company sign-in, budgets and data rules.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/internal/app"
)

// Build metadata, set by the linker at release time.
var (
	// Version is the release version.
	Version = "dev"

	// Commit is the git commit the binary was built from.
	Commit = "none"

	// Date is the build date.
	Date = "unknown"
)

func main() {
	os.Exit(run())
}

// run executes the command line and returns the process exit code.
func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	application := app.New(
		app.WithBuild(app.Build{Version: Version, Commit: Commit, Date: Date}),
		app.WithEnvironment(os.LookupEnv),
	)

	root := commands.NewRoot(commands.WithApp(application))
	root.SetArgs(os.Args[1:])
	root.SetIn(os.Stdin)
	root.SetOut(os.Stdout)
	root.SetErr(os.Stderr)

	if failed, executeErr := root.ExecuteContextC(ctx); executeErr != nil {
		return support.DisplayError(os.Stderr, failed, executeErr)
	}

	return support.ExitOK
}
