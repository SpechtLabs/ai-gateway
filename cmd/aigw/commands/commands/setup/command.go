// Package setup implements `aigw setup`, which connects the coding agents on
// a person's machine to the gateway they signed in for.
package setup

import (
	"fmt"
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
	env     bool
}

// outcome is what happened for one program.
type outcome struct {
	setup.Result

	// Skipped is set for a program that isn't on the machine and that the
	// person didn't name.
	Skipped bool `json:"skipped,omitempty"`

	// Servers is set for the file a program keeps its MCP servers in, where
	// that is another one than its settings file. The program writes much
	// of its own into such a file, so the content is left out and the diff
	// says what changes.
	Servers bool `json:"mcpServers,omitempty"`

	// Changes are the lines a dry run would change.
	Changes string `json:"diff,omitempty"`
}

// NewCommand returns the `aigw setup` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)
	chosen := &flags{}

	cmd := &cobra.Command{
		Use:   "setup [" + strings.Join(setup.Names(), "|") + "]...",
		Short: "Connect your coding agents to the gateway",
		Long: "Write the gateway into the settings of your coding agents:\n" + setup.Listed() + ".\n\n" +
			"Each file gets the gateway's address and a way to sign in that renews itself:\n" +
			"`aigw token` as the command the program runs for its token. " + starters() + "\n" +
			"can't run a command, so they read the token from the environment, and you\n" +
			"start them with `aigw run`. No token is ever written into a file.\n\n" +
			"Claude Code and Codex ask the gateway which models you may use. The others\n" +
			"get the list written into their file, each model with the API the gateway\n" +
			"says suits it best, so run the command again when your models change;\n" +
			"`aigw status` says when a file is behind.\n\n" +
			"The gateway's MCP servers go into " + tooled() + ",\n" +
			"as entries named `aigw-<server>` that get their sign-in from aigw whenever\n" +
			"they connect. Run the command again when your servers change. The other\n" +
			"programs can't run a command for that, and get none.\n\n" +
			"Each program also sends the header `" + setup.SetupHeader + "` with the version of this\n" +
			"aigw, by which your admin can ask for a setup that is new enough. A file that\n" +
			"differs in that version alone counts as up to date.\n\n" +
			"Only the gateway's entries change. Everything else in a file stays as you\n" +
			"wrote it, comments included, and the file as it was is kept beside it with\n" +
			"the ending `.bak`.\n\n" +
			"`--dry-run` shows the lines that would change and writes nothing. It is the\n" +
			"one way to run the command before you have signed in, with `--gateway`.\n\n" +
			"Without a name, every program found on this machine is connected. Name one to\n" +
			"connect it alone, or before you start it for the first time. `--remove` takes\n" +
			"the gateway out again and puts back what it replaced.\n\n" +
			"For any other program, `--env` prints the variables that the SDKs for the\n" +
			"OpenAI and the Anthropic API read, and writes nothing.",
		Example: "  aigw login https://ai.example.com && aigw setup\n" +
			"  aigw setup --dry-run\n" +
			"  aigw setup codex\n" +
			"  aigw setup --remove\n" +
			"  eval \"$(aigw setup --env)\"",
		ValidArgs: setup.Names(),
		Args: func(_ *cobra.Command, arguments []string) error {
			for _, name := range arguments {
				if _, known := setup.Find(name); !known {
					return support.Usage(fmt.Sprintf("`aigw setup` doesn't know the program %q.", name),
						"Use one of: "+strings.Join(setup.Names(), ", ")+".", "For another program, `aigw setup --env` prints what the SDKs for the Anthropic and the OpenAI API read.")
				}
			}

			return nil
		},
		RunE: func(cmd *cobra.Command, arguments []string) error {
			if chosen.env {
				return printEnv(cmd, cfg, chosen, arguments)
			}

			return run(cmd, cfg, chosen, arguments)
		},
	}

	cmd.Flags().StringVar(&chosen.gateway, "gateway", "", "address of the gateway, if not the one you signed in for ("+support.EnvGateway+")")
	cmd.Flags().BoolVarP(&chosen.dryRun, "dry-run", "n", false, "show the lines that would change and write nothing")
	cmd.Flags().BoolVar(&chosen.others, "other-models", true, "write the models a program doesn't find by itself into its file")
	cmd.Flags().BoolVar(&chosen.remove, "remove", false, "take the gateway out of the files and put back what it replaced")

	cmd.Flags().BoolVar(&chosen.env, "env", false, "print the variables for any other program, as lines for your shell, and write nothing")

	// The first releases called the dry run `--print`.
	cmd.Flags().BoolVar(&chosen.dryRun, "print", false, "show the lines that would change and write nothing")
	_ = cmd.Flags().MarkDeprecated("print", "use --dry-run")

	return cmd
}

// tooled names the programs that get the gateway's MCP servers.
func tooled() string {
	var names []string

	for _, client := range setup.Clients() {
		if _, has := client.(setup.Tooled); has {
			names = append(names, client.Title())
		}
	}

	return both(names)
}

// starters names the programs that are started with `aigw run`.
func starters() string {
	var names []string

	for _, client := range setup.Clients() {
		if _, starts := client.(setup.Starter); starts {
			names = append(names, client.Title())
		}
	}

	return strings.Join(names, " and ")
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

		results, changeErr := change(cmd, machine, client, plan, chosen, len(names) > 0)
		if changeErr != nil {
			return changeErr
		}

		outcomes = append(outcomes, results...)
	}

	found := slices.ContainsFunc(outcomes, func(result outcome) bool { return !result.Skipped })

	if !found && chosen.remove {
		return humane.New("None of "+strings.Join(setup.Titles(), ", ")+" was found on this machine, so there is nothing to take the gateway out of.",
			"Name the program whose file you mean, such as `aigw setup --remove "+setup.Names()[0]+"`.")
	}

	if !found {
		return humane.New("None of "+strings.Join(setup.Titles(), ", ")+" was found on this machine.",
			"Install one and start it once, then run the command again.",
			"Or name the one to connect before its first start, such as `aigw setup "+setup.Names()[0]+"`.",
			"For another program, `aigw setup --env` prints what the SDKs for the Anthropic and the OpenAI API read.")
	}

	if emitErr := support.Emit(cmd, outcomes, describe(outcomes, plan, chosen)); emitErr != nil {
		return emitErr
	}

	return nil
}

// change runs the command for one program, file by file. A program that
// isn't on the machine is skipped, unless the person named it.
func change(cmd *cobra.Command, machine setup.Machine, client setup.Client, plan setup.Plan, chosen *flags, named bool) ([]outcome, humane.Error) {
	if !named && !machine.Installed(client) {
		skipped := outcome{Skipped: true}
		skipped.Client, skipped.Title, skipped.Path = client.Name(), client.Title(), client.Path(machine.Home, machine.Lookup)

		return []outcome{skipped}, nil
	}

	var outcomes []outcome

	for position, file := range setup.Files(client) {
		var (
			result    setup.Result
			changeErr humane.Error
		)

		if chosen.remove {
			result, changeErr = machine.Remove(cmd.Context(), file, chosen.dryRun)
		} else {
			result, changeErr = machine.Update(cmd.Context(), file, plan, chosen.dryRun)
		}

		if changeErr != nil {
			return outcomes, changeErr
		}

		printed := shown(result, chosen)
		if position == 0 {
			outcomes = append(outcomes, printed)

			continue
		}

		// The file with the MCP servers is worth a word only when a run
		// changes it, or when there are servers to have in it.
		if result.Changed || len(plan.Servers) > 0 {
			printed.Servers, printed.Content = true, ""
			outcomes = append(outcomes, printed)
		}
	}

	return outcomes, nil
}

// shown is a result as the command prints it. The files hold what other
// tools put there, keys included, and the output of this command ends up
// in terminals and logs, so the value of a credential is hidden in the
// content as it is in the diff.
func shown(result setup.Result, chosen *flags) outcome {
	printed := outcome{Result: result}

	if chosen.dryRun {
		printed.Changes = result.Diff()
	}

	printed.Content = setup.Hide(result.Content)

	return printed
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
			support.Note(cmd, "You are not signed in, so the models are left out of this preview.")
		case chosen.gateway != "":
			// The advice names the gateway the person just gave.
			return setup.Plan{}, humane.New("You are not signed in, and `aigw setup` asks the gateway for your models.",
				"Run `aigw login "+chosen.gateway+"` first.",
				"`--dry-run` shows what would change without it.")
		default:
			return setup.Plan{}, freshErr
		}
	}

	plan, planErr := support.Plan(cmd.Context(), client, token, cfg.application.Build().Version)
	if planErr != nil {
		return plan, planErr
	}

	// The MCP servers need the sign-in too, with or without the models.
	// Without it, or without the gateway's answer, the entries stay as
	// they are.
	if token == "" {
		token, _ = store.Fresh(cmd.Context())
	}

	if token == "" {
		return plan, nil
	}

	servers, serversErr := support.Servers(cmd.Context(), client, token)
	if serversErr != nil {
		support.Note(cmd, serversErr.Error()+" The entries for MCP servers stay as they are.")

		return plan, nil
	}

	plan.Servers, plan.ServersKnown = servers, true

	return plan, nil
}

// describe says in words what happened to every program, and what to do
// next.
func describe(outcomes []outcome, plan setup.Plan, chosen *flags) string {
	var text strings.Builder

	changed := false

	var absent []string

	for _, result := range outcomes {
		changed = changed || result.Changed

		switch {
		case result.Skipped:
			absent = append(absent, result.Title+" ("+result.Client+")")
		case chosen.dryRun:
			text.WriteString(preview(result))
		case chosen.remove:
			text.WriteString(removed(result))
		default:
			text.WriteString(connected(result, plan))
		}

		for _, finding := range result.Findings {
			label := "note   "
			if finding.Severity == setup.Problem {
				label = "problem"
			}

			fmt.Fprintf(&text, "  %s  %s\n", label, finding.Text)
		}
	}

	if !chosen.remove {
		text.WriteString(servers(outcomes, plan))
	}

	if len(absent) > 0 {
		text.WriteString("Not on this machine: " + strings.Join(absent, ", ") + ".\n  `aigw setup <name>` connects one anyway, before its first start.\n")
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

// servers says which programs have the gateway's MCP servers, and which get
// none.
func servers(outcomes []outcome, plan setup.Plan) string {
	if len(plan.Servers) == 0 {
		return ""
	}

	var with, without, keys []string

	for _, result := range outcomes {
		client, known := setup.Find(result.Client)
		if !known || result.Skipped || result.Servers {
			continue
		}

		if _, tooled := client.(setup.Tooled); tooled {
			with = append(with, result.Title)

			continue
		}

		without = append(without, result.Title)
	}

	for _, server := range plan.Servers {
		keys = append(keys, server.Key)
	}

	text := ""
	if len(with) > 0 {
		text += fmt.Sprintf("MCP servers in %s: %s.\n  `aigw mcp list` says which of them want your own account.\n", both(with), strings.Join(keys, ", "))
	}

	if len(without) > 0 {
		text += fmt.Sprintf("No MCP servers in %s: no command renews the sign-in there, and aigw writes no token into a file.\n", both(without))
	}

	return text
}

// both joins names for a sentence, such as "Codex and OpenCode".
func both(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}

	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// tools describes the file a program keeps its MCP servers in, after a run
// that connects the program.
func tools(result outcome, plan setup.Plan) string {
	sentence := fmt.Sprintf("%s now has the MCP servers of %s.", result.Title, plan.Gateway)

	switch {
	case !result.Changed:
		return fmt.Sprintf("%s already has the MCP servers of %s.\n  file     %s\n", result.Title, plan.Gateway, file(result))
	case len(plan.Servers) == 0:
		sentence = fmt.Sprintf("%s no longer has MCP servers of %s.", result.Title, plan.Gateway)
	}

	if result.Backup == "" {
		return fmt.Sprintf("%s\n  wrote    %s\n", sentence, file(result))
	}

	return fmt.Sprintf("%s\n  changed  %s\n  before   %s\n", sentence, file(result), result.Backup)
}

// connected describes a program after a run that connects it.
func connected(result outcome, plan setup.Plan) string {
	if result.Servers {
		return tools(result, plan)
	}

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
	if result.Servers && result.Removed {
		return fmt.Sprintf("%s no longer has the gateway's MCP servers.\n  removed  %s, which held nothing else\n  before   %s\n", result.Title, file(result), result.Backup)
	}

	if result.Servers {
		return fmt.Sprintf("%s no longer has the gateway's MCP servers.\n  changed  %s\n  before   %s\n", result.Title, file(result), result.Backup)
	}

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
