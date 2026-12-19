// Package setup implements `aigw setup`, which connects the coding agents on
// a person's machine to the gateway they signed in for.
package setup

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/client/gateway"
	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
	"github.com/spechtlabs/ai-gateway/pkg/identity/login"
)

const envGateway = "AIGW_GATEWAY"

// flags are what the person chose.
type flags struct {
	gateway string
	print   bool
	others  bool
}

// NewCommand returns the `aigw setup` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)

	var chosen flags

	cmd := &cobra.Command{
		Use:   "setup [" + strings.Join(setup.Clients(), "|") + "]...",
		Short: "Connect Claude Code and Codex to the gateway",
		Long: "Write the gateway into the configuration of Claude Code and Codex.\n\n" +
			"The files get the gateway's address and `aigw token` as the way to sign in.\n" +
			"Both programs then ask the gateway which models you may use, so nothing\n" +
			"here needs to change when the models do. Everything else in the files stays,\n" +
			"and the file as it was is kept beside it with the ending `.bak`.\n\n" +
			"Without a name, both programs are set up.",
		Example:   "  aigw login https://ai.example.com && aigw setup\n  aigw setup codex --print",
		ValidArgs: setup.Clients(),
		Args: func(_ *cobra.Command, arguments []string) error {
			for _, name := range arguments {
				if !slices.Contains(setup.Clients(), name) {
					return humane.New(fmt.Sprintf("`aigw setup` doesn't know the program %q.", name), "Use one of: "+strings.Join(setup.Clients(), ", ")+".")
				}
			}

			return nil
		},
		RunE: func(cmd *cobra.Command, arguments []string) error {
			return run(cmd, cfg, chosen, arguments)
		},
	}

	cmd.Flags().StringVar(&chosen.gateway, "gateway", "", "address of the gateway, if not the one you signed in for ("+envGateway+")")
	cmd.Flags().BoolVar(&chosen.print, "print", false, "show what would be written and change nothing")
	cmd.Flags().BoolVar(&chosen.others, "other-models", true, "add models that aren't Claude to Claude Code's model picker by name")

	return cmd
}

func run(cmd *cobra.Command, cfg *config, chosen flags, clients []string) error {
	if len(clients) == 0 {
		clients = setup.Clients()
	}

	store, storeErr := support.SessionStore()
	if storeErr != nil {
		return storeErr
	}

	client, clientErr := gatewayOf(cfg, chosen, store)
	if clientErr != nil {
		return clientErr
	}

	plan, planErr := planFor(cmd, client, store, chosen.others && slices.Contains(clients, setup.ClientClaudeCode))
	if planErr != nil {
		return planErr
	}

	home, homeErr := os.UserHomeDir()
	if homeErr != nil {
		return humane.Wrap(homeErr, "Your home directory is unknown.", "Set HOME.")
	}

	results := make([]setup.Result, 0, len(clients))

	for _, name := range clients {
		result, updateErr := setup.Update(name, setup.Path(name, home, cfg.application.Lookup), plan, chosen.print)
		if updateErr != nil {
			return updateErr
		}

		results = append(results, result)
	}

	if emitErr := support.Emit(cmd, results, describe(results, plan, chosen.print)); emitErr != nil {
		return emitErr
	}

	return nil
}

// gatewayOf finds the gateway: the flag, the variable, or the one the person
// signed in for.
func gatewayOf(cfg *config, chosen flags, store *login.Store) (*gateway.Client, humane.Error) {
	address := chosen.gateway
	if address == "" {
		address, _ = cfg.application.Lookup(envGateway)
	}

	if address == "" {
		remembered, _, sessionErr := store.Addresses()
		if sessionErr != nil {
			return nil, sessionErr
		}

		address = remembered
	}

	if address == "" {
		return nil, humane.New("The address of the gateway is unknown.", "Sign in with `aigw login https://ai.example.com`, which remembers it.", "Or pass `--gateway`.")
	}

	return gateway.New(address)
}

// planFor collects what to write. With others it asks the gateway for the
// models Claude Code wouldn't find by itself.
func planFor(cmd *cobra.Command, client *gateway.Client, store *login.Store, others bool) (setup.Plan, humane.Error) {
	plan := setup.Plan{Gateway: client.Address()}

	program, programErr := os.Executable()
	if programErr != nil {
		return plan, humane.Wrap(programErr, "The path of `aigw` is unknown.", "Run it by its full path.")
	}

	if resolved, resolveErr := filepath.EvalSymlinks(program); resolveErr == nil {
		program = resolved
	}

	plan.Program = program

	if !others {
		return plan, nil
	}

	token, tokenErr := store.Fresh(cmd.Context())
	if tokenErr != nil {
		return plan, tokenErr
	}

	models, modelsErr := client.Models(cmd.Context(), token)
	if modelsErr != nil {
		return plan, modelsErr
	}

	for _, model := range models {
		if !setup.Found(model.ID) {
			plan.OtherModels = append(plan.OtherModels, setup.Model{Name: model.ID, Label: model.DisplayName, Description: model.Description})
		}
	}

	return plan, nil
}

// describe says in words what happened, or shows the files for `--print`.
func describe(results []setup.Result, plan setup.Plan, dryRun bool) string {
	var text strings.Builder

	for _, result := range results {
		switch {
		case dryRun:
			fmt.Fprintf(&text, "# %s\n%s\n", result.Path, result.Content)
		case !result.Changed:
			fmt.Fprintf(&text, "%s is already set up: %s\n", result.Client, result.Path)
		case result.Backup != "":
			fmt.Fprintf(&text, "%s now uses %s: %s (the file as it was: %s)\n", result.Client, plan.Gateway, result.Path, result.Backup)
		default:
			fmt.Fprintf(&text, "%s now uses %s: %s\n", result.Client, plan.Gateway, result.Path)
		}
	}

	if !dryRun {
		text.WriteString("Start the program again, and pick a model with `/model`.")
	}

	return strings.TrimRight(text.String(), "\n")
}
