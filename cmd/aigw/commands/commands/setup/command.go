// Package setup implements `aigw setup`, which connects the coding agents on
// a person's machine to the gateway they signed in for.
package setup

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
)

// flags are what the person chose.
type flags struct {
	gateway string
	dryRun  bool
	others  bool
	remove  bool
}

// outcome is what happened for one program.
type outcome struct {
	setup.Result

	// Skipped is set for a program that isn't on the machine and that the
	// person didn't name.
	Skipped bool `json:"skipped,omitempty"`

	// Changes are the lines a dry run would change.
	Changes string `json:"diff,omitempty"`
}

// NewCommand returns the `aigw setup` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)
	chosen := &flags{}
	programs := strings.Join(setup.Titles(), " and ")

	cmd := &cobra.Command{
		Use:   "setup [" + strings.Join(setup.Names(), "|") + "]...",
		Short: "Connect " + programs + " to the gateway",
		Long: "Write the gateway into the settings of " + programs + ".\n\n" +
			"Each file gets the gateway's address and `aigw token` as the way to sign in.\n" +
			"The programs then ask the gateway which models you may use, so nothing here\n" +
			"needs to change when the models do.\n\n" +
			"Only the gateway's entries change. Everything else in a file stays as you\n" +
			"wrote it, and the file as it was is kept beside it with the ending `.bak`.\n" +
			"`--dry-run` shows the lines that would change and writes nothing. With\n" +
			"`--gateway` it works before you have signed in.\n\n" +
			"Without a name, every program found on this machine is connected. Name one to\n" +
			"connect it alone, or before you start it for the first time. `--remove` takes\n" +
			"the gateway out again and puts back what it replaced.",
		Example: "  aigw login https://ai.example.com && aigw setup\n" +
			"  aigw setup --dry-run\n" +
			"  aigw setup codex\n" +
			"  aigw setup --remove",
		ValidArgs: setup.Names(),
		Args: func(_ *cobra.Command, arguments []string) error {
			for _, name := range arguments {
				if _, known := setup.Find(name); !known {
					return support.Usage(fmt.Sprintf("`aigw setup` doesn't know the program %q.", name),
						"Use one of: "+strings.Join(setup.Names(), ", ")+".", "For another program, see \"Other programs\" in the documentation: any tool for the Anthropic or OpenAI API works with `aigw token`.")
				}
			}

			return nil
		},
		RunE: func(cmd *cobra.Command, arguments []string) error {
			return run(cmd, cfg, chosen, arguments)
		},
	}

	cmd.Flags().StringVar(&chosen.gateway, "gateway", "", "address of the gateway, if not the one you signed in for ("+support.EnvGateway+")")
	cmd.Flags().BoolVarP(&chosen.dryRun, "dry-run", "n", false, "show the lines that would change and write nothing")
	cmd.Flags().BoolVar(&chosen.others, "other-models", true, "add models a program doesn't find by itself to its model picker by name")
	cmd.Flags().BoolVar(&chosen.remove, "remove", false, "take the gateway out of the files and put back what it replaced")

	// The first releases called the dry run `--print`.
	cmd.Flags().BoolVar(&chosen.dryRun, "print", false, "show the lines that would change and write nothing")
	_ = cmd.Flags().MarkDeprecated("print", "use --dry-run")

	return cmd
}

func run(cmd *cobra.Command, cfg *config, chosen *flags, names []string) error {
	machine, machineErr := support.Machine(cfg.application.Lookup)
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

	outcomes := make([]outcome, 0, len(setup.Clients()))

	for _, client := range setup.Clients() {
		if len(names) > 0 && !slices.Contains(names, client.Name()) {
			continue
		}

		result, changeErr := change(cmd, machine, client, plan, chosen, len(names) > 0)
		if changeErr != nil {
			return changeErr
		}

		outcomes = append(outcomes, result)
	}

	if !slices.ContainsFunc(outcomes, func(result outcome) bool { return !result.Skipped }) {
		return humane.New("None of "+strings.Join(setup.Titles(), ", ")+" was found on this machine.",
			"Install one and start it once, then run the command again.",
			"Or name the one to connect before its first start, such as `aigw setup "+setup.Names()[0]+"`.")
	}

	if emitErr := support.Emit(cmd, outcomes, describe(outcomes, plan, chosen)); emitErr != nil {
		return emitErr
	}

	return nil
}

// change runs the command for one program. A program that isn't on the
// machine is skipped, unless the person named it.
func change(cmd *cobra.Command, machine setup.Machine, client setup.Client, plan setup.Plan, chosen *flags, named bool) (outcome, humane.Error) {
	if !named && !machine.Installed(client) {
		skipped := outcome{Skipped: true}
		skipped.Client, skipped.Title, skipped.Path = client.Name(), client.Title(), client.Path(machine.Home, machine.Lookup)

		return skipped, nil
	}

	if chosen.remove {
		result, removeErr := machine.Remove(cmd.Context(), client, chosen.dryRun)

		return outcome{Result: result, Changes: changes(result, chosen)}, removeErr
	}

	result, updateErr := machine.Update(cmd.Context(), client, plan, chosen.dryRun)

	return outcome{Result: result, Changes: changes(result, chosen)}, updateErr
}

func changes(result setup.Result, chosen *flags) string {
	if !chosen.dryRun {
		return ""
	}

	return result.Diff()
}

// planFor collects what to write: the gateway, the path of this program,
// and the models the person may use.
func planFor(cmd *cobra.Command, cfg *config, chosen *flags) (setup.Plan, humane.Error) {
	store, storeErr := cfg.sessions()
	if storeErr != nil {
		return setup.Plan{}, storeErr
	}

	client, clientErr := support.NeedGateway(chosen.gateway, cfg.application.Lookup, store)
	if clientErr != nil {
		return setup.Plan{}, clientErr
	}

	token := ""

	if chosen.others {
		fresh, freshErr := store.Fresh(cmd.Context())

		switch {
		case freshErr == nil:
			token = fresh
		case chosen.dryRun && !chosen.remove:
			// A preview is for people who have no account yet, too.
			support.Note(cmd, "You are not signed in, so the rows for the model picker are left out of this preview.")
		default:
			return setup.Plan{}, freshErr
		}
	}

	return support.Plan(cmd.Context(), client, token)
}

// describe says in words what happened to every program, and what to do
// next.
func describe(outcomes []outcome, plan setup.Plan, chosen *flags) string {
	var text strings.Builder

	changed := false

	for _, result := range outcomes {
		changed = changed || result.Changed

		switch {
		case result.Skipped:
			fmt.Fprintf(&text, "%s isn't on this machine: there is no %s.\n  `aigw setup %s` connects it anyway, before its first start.\n", result.Title, filepath.Dir(result.Path), result.Client)
		case chosen.dryRun:
			text.WriteString(preview(result))
		case chosen.remove:
			text.WriteString(removed(result))
		default:
			text.WriteString(connected(result, plan))
		}

		for _, warning := range result.Warnings {
			fmt.Fprintf(&text, "  warning  %s\n", warning)
		}
	}

	switch {
	case chosen.dryRun && changed:
		text.WriteString("\nNothing was written. Run the command without `--dry-run` to make the changes.")
	case chosen.dryRun:
		text.WriteString("\nNothing would change.")
	case !chosen.remove && changed:
		text.WriteString("\nStart the programs again, then pick a model with `/model`. `aigw status` checks the connection.")
	case !chosen.remove:
		text.WriteString("\nNothing had to change. `aigw status` checks the connection.")
	}

	return strings.TrimRight(text.String(), "\n")
}

// connected describes a program after a run that connects it.
func connected(result outcome, plan setup.Plan) string {
	if !result.Changed {
		return fmt.Sprintf("%s already uses %s.\n  file     %s\n", result.Title, plan.Gateway, file(result))
	}

	if result.Backup == "" {
		return fmt.Sprintf("%s now uses %s.\n  wrote    %s\n", result.Title, plan.Gateway, file(result))
	}

	return fmt.Sprintf("%s now uses %s.\n  changed  %s\n  before   %s\n", result.Title, plan.Gateway, file(result), result.Backup)
}

// removed describes a program after a run with `--remove`.
func removed(result outcome) string {
	switch {
	case !result.Changed:
		return fmt.Sprintf("%s has no gateway in its settings.\n  file     %s\n", result.Title, file(result))
	case result.Removed:
		return fmt.Sprintf("%s no longer uses the gateway.\n  removed  %s, which held nothing else\n  before   %s\n", result.Title, file(result), result.Backup)
	default:
		return fmt.Sprintf("%s no longer uses the gateway.\n  changed  %s\n  before   %s\n", result.Title, file(result), result.Backup)
	}
}

// preview describes what a run without `--dry-run` would do to a program.
func preview(result outcome) string {
	if !result.Changed {
		return fmt.Sprintf("%s: %s would stay as it is.\n", result.Title, file(result))
	}

	return fmt.Sprintf("%s: %s would change:\n%s\n", result.Title, file(result), result.Changes)
}

// file names the file of a result, and the file behind it for a link.
func file(result outcome) string {
	if result.Target == "" {
		return result.Path
	}

	return result.Path + " (a link to " + result.Target + ")"
}
