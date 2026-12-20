// Package run implements `aigw run`, which starts a program with a fresh
// token in its environment, for programs that can't run a command to get
// one.
package run

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
)

// NewCommand returns the `aigw run` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)

	cmd := &cobra.Command{
		Use:   "run [--] program [argument]...",
		Short: "Start a program with a fresh token in its environment",
		Long: "Start a program with a token for the gateway in its environment, and with\n" +
			"nothing else changed. It is for the programs that read their token from the\n" +
			"environment and can't run a command to get one: " + starters() + ".\n" +
			"`aigw setup` makes them read these variables, which all get the same token:\n" +
			strings.Join(setup.Variables(), ", ") + ".\n\n" +
			"The program keeps the token it started with. The token lasts as long as your\n" +
			"identity provider says, often an hour; when the gateway answers 401, close\n" +
			"the program and start it the same way again. Programs that run `aigw token`\n" +
			"themselves need none of this.\n\n" +
			"The variables are set for this one program and what it starts, and never\n" +
			"written to a file. Only programs you trust with your sign-in belong here.",
		Example: "  aigw run -- zed\n" +
			"  aigw run -- kilo --model aigw/claude-opus-5-5",
		Args: support.Args(1, maxArguments, "the program to start"),
		RunE: func(cmd *cobra.Command, arguments []string) error {
			return run(cmd, cfg, arguments)
		},
	}

	// What follows the program's name belongs to the program.
	cmd.Flags().SetInterspersed(false)

	return cmd
}

// maxArguments is more than a command line holds.
const maxArguments = 1 << 20

func run(cmd *cobra.Command, cfg *config, arguments []string) error { //nolint:golint-sl,nolintlint // RunE returns error.
	program, lookErr := exec.LookPath(arguments[0])
	if lookErr != nil {
		return humane.Wrap(lookErr, fmt.Sprintf("aigw found no program named %q.", arguments[0]),
			"Check the spelling, or give the full path of the program.")
	}

	store, storeErr := cfg.sessions()
	if storeErr != nil {
		return storeErr
	}

	fresh, freshErr := store.Fresh(cmd.Context())
	if freshErr != nil {
		return freshErr
	}

	environment := os.Environ()
	for _, name := range setup.Variables() {
		environment = append(environment, name+"="+fresh)
	}

	if startErr := cfg.start(cmd.Context(), program, arguments, environment); startErr != nil {
		return humane.Wrap(startErr, "The program "+program+" didn't start.", "Check that the file can be run: `ls -l "+program+"`.")
	}

	return nil
}

// starters names the programs that need this command.
func starters() string {
	var names []string

	for _, client := range setup.Clients() {
		if _, starts := client.(setup.Starter); starts {
			names = append(names, client.Title())
		}
	}

	return strings.Join(names, " and ")
}
