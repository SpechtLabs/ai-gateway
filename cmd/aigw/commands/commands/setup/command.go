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
	remove  bool
}

// NewCommand returns the `aigw setup` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)

	var chosen flags

	programs := strings.Join(setup.Titles(), " and ")

	cmd := &cobra.Command{
		Use:   "setup [" + strings.Join(setup.Names(), "|") + "]...",
		Short: "Connect " + programs + " to the gateway",
		Long: "Write the gateway into the configuration of " + programs + ".\n\n" +
			"The files get the gateway's address and `aigw token` as the way to sign in.\n" +
			"The programs then ask the gateway which models you may use, so nothing\n" +
			"here needs to change when the models do. Everything else in the files stays,\n" +
			"and the file as it was is kept beside it with the ending `.bak`.\n\n" +
			"Without a name, every program is set up. `--remove` takes the gateway out\n" +
			"again and leaves the rest of the files alone.",
		Example:   "  aigw login https://ai.example.com && aigw setup\n  aigw setup codex --print\n  aigw setup --remove",
		ValidArgs: setup.Names(),
		Args: func(_ *cobra.Command, arguments []string) error {
			for _, name := range arguments {
				if _, known := setup.Find(name); !known {
					return humane.New(fmt.Sprintf("`aigw setup` doesn't know the program %q.", name), "Use one of: "+strings.Join(setup.Names(), ", ")+".")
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
	cmd.Flags().BoolVar(&chosen.others, "other-models", true, "add models a program doesn't find by itself to its model picker by name")
	cmd.Flags().BoolVar(&chosen.remove, "remove", false, "take the gateway out of the files again")

	return cmd
}

func run(cmd *cobra.Command, cfg *config, chosen flags, names []string) error {
	clients := setup.Clients()
	if len(names) > 0 {
		clients = slices.DeleteFunc(clients, func(client setup.Client) bool { return !slices.Contains(names, client.Name()) })
	}

	machine, machineErr := machineOf(cfg)
	if machineErr != nil {
		return machineErr
	}

	plan := setup.Plan{}

	if !chosen.remove {
		planned, planErr := planFor(cmd, cfg, chosen)
		if planErr != nil {
			return planErr
		}

		plan = planned
	}

	results := make([]setup.Result, 0, len(clients))

	for _, client := range clients {
		result, changeErr := change(machine, client, plan, chosen)
		if changeErr != nil {
			return changeErr
		}

		results = append(results, result)
	}

	if emitErr := support.Emit(cmd, results, describe(results, plan, chosen)); emitErr != nil {
		return emitErr
	}

	return nil
}

func change(machine setup.Machine, client setup.Client, plan setup.Plan, chosen flags) (setup.Result, humane.Error) {
	if chosen.remove {
		return machine.Remove(client, chosen.print)
	}

	return machine.Update(client, plan, chosen.print)
}

// machineOf says where the person's files are.
func machineOf(cfg *config) (setup.Machine, humane.Error) {
	home, homeErr := os.UserHomeDir()
	if homeErr != nil {
		return setup.Machine{}, humane.Wrap(homeErr, "Your home directory is unknown.", "Set HOME.")
	}

	settings, settingsErr := os.UserConfigDir()
	if settingsErr != nil {
		return setup.Machine{}, humane.Wrap(settingsErr, "The directory for settings is unknown.", "Set HOME.")
	}

	return setup.Machine{Home: home, Lookup: cfg.application.Lookup, State: filepath.Join(settings, "aigw", "setup.json")}, nil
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

// planFor collects what to write: the gateway, the path of this program,
// and the models the person may use.
func planFor(cmd *cobra.Command, cfg *config, chosen flags) (setup.Plan, humane.Error) {
	store, storeErr := support.SessionStore()
	if storeErr != nil {
		return setup.Plan{}, storeErr
	}

	client, clientErr := gatewayOf(cfg, chosen, store)
	if clientErr != nil {
		return setup.Plan{}, clientErr
	}

	plan := setup.Plan{Gateway: client.Address()}

	program, programErr := os.Executable()
	if programErr != nil {
		return plan, humane.Wrap(programErr, "The path of `aigw` is unknown.", "Run it by its full path.")
	}

	if resolved, resolveErr := filepath.EvalSymlinks(program); resolveErr == nil {
		program = resolved
	}

	plan.Program = program

	if !chosen.others {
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
		plan.Models = append(plan.Models, setup.Model{Name: model.ID, Label: model.DisplayName, Description: model.Description})
	}

	return plan, nil
}

// describe says in words what happened, or shows the files for `--print`.
func describe(results []setup.Result, plan setup.Plan, chosen flags) string {
	var text strings.Builder

	for _, result := range results {
		switch {
		case chosen.print:
			fmt.Fprintf(&text, "# %s\n%s\n", result.Path, result.Content)
		case !result.Changed && chosen.remove:
			fmt.Fprintf(&text, "%s has nothing of the gateway: %s\n", result.Title, result.Path)
		case !result.Changed:
			fmt.Fprintf(&text, "%s is already set up: %s\n", result.Title, result.Path)
		case chosen.remove:
			fmt.Fprintf(&text, "%s no longer uses the gateway: %s (the file as it was: %s)\n", result.Title, result.Path, result.Backup)
		case result.Backup != "":
			fmt.Fprintf(&text, "%s now uses %s: %s (the file as it was: %s)\n", result.Title, plan.Gateway, result.Path, result.Backup)
		default:
			fmt.Fprintf(&text, "%s now uses %s: %s\n", result.Title, plan.Gateway, result.Path)
		}
	}

	if !chosen.print && !chosen.remove {
		text.WriteString("Start the program again, and pick a model with `/model`.")
	}

	return strings.TrimRight(text.String(), "\n")
}
