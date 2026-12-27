package models

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/config/explain"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/survey"
)

// listed is a row of the list of a configuration file.
type listed struct {
	Name      string   `json:"name"`
	Upstreams []string `json:"upstreams"`
	Access    string   `json:"access"`
}

// offered is a row of the list a gateway gives the person who asks.
type offered struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName,omitempty"`
	Description string `json:"description,omitempty"`
}

func newGetCommand(opts *options) *cobra.Command {
	named := ""

	cmd := &cobra.Command{
		Use:     "get [model]",
		Aliases: []string{"list", "ls"},
		Short:   "List the models you may use, or those of a configuration file",
		Long: "List the models you may use at the gateway you signed in for.\n\n" +
			"With a configuration file, it lists the models of that file instead, where\n" +
			"they run and who may use them, which is what the gateway's operators look at.\n" +
			"That is the case with `--config`, with AIGW_CONFIG, and in a directory that\n" +
			"holds an aigw.yaml.",
		Example: "  aigw models get\n  aigw models get claude-opus-5-5 --output json\n  aigw models get --gateway https://ai.example.com\n  aigw models get --config aigw.yaml",
		Args:    support.Args(0, 1, "the name of one model"),
		ValidArgsFunction: func(cmd *cobra.Command, arguments []string, _ string) ([]string, cobra.ShellCompDirective) {
			return configured(cmd, opts, arguments), cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if !support.HasConfig(cmd) {
				return runOffered(cmd, opts, named, args)
			}

			return runGet(cmd, opts, args)
		},
	}

	cmd.Flags().StringVar(&named, "gateway", "", "address of the gateway to ask, if not the one you signed in for ("+support.EnvGateway+")")

	return cmd
}

func runGet(cmd *cobra.Command, opts *options, names []string) error {
	path := support.ConfigPath(cmd)

	settings, loadErr := opts.application.LoadConfig(cmd.Context(), path)
	if loadErr != nil {
		return loadErr
	}

	policies, policyErr := opts.application.Policies(cmd.Context(), settings)
	if policyErr != nil {
		return policyErr
	}

	rows := list(cmd.Context(), settings, policies, names)
	if len(rows) == 0 {
		return humane.New(fmt.Sprintf("%s has no model %q.", path, strings.Join(names, " ")), "Run `aigw models get --config "+path+"` for the list.")
	}

	var text strings.Builder

	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "MODEL\tUPSTREAMS\tACCESS")

	for _, row := range rows {
		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\n", row.Name, strings.Join(row.Upstreams, ", "), row.Access)
	}

	_ = table.Flush()

	if emitErr := support.Emit(cmd, rows, strings.TrimSuffix(text.String(), "\n")); emitErr != nil {
		return emitErr
	}

	return nil
}

// runOffered asks the gateway of the session which models the person may
// use.
func runOffered(cmd *cobra.Command, opts *options, named string, names []string) error {
	store, storeErr := opts.sessions()
	if storeErr != nil {
		return storeErr
	}

	client, clientErr := support.NeedGateway(named, opts.application.Lookup, store)
	if clientErr != nil {
		return clientErr
	}

	token, freshErr := store.Fresh(cmd.Context())
	if freshErr != nil {
		return freshErr
	}

	models, modelsErr := client.Models(cmd.Context(), token)
	if modelsErr != nil {
		return modelsErr
	}

	rows := make([]offered, 0, len(models))

	for _, model := range models {
		if len(names) == 0 || slices.Contains(names, model.ID) {
			rows = append(rows, offered{Name: model.ID, DisplayName: model.DisplayName, Description: model.Description})
		}
	}

	if len(rows) == 0 && len(names) > 0 {
		return humane.New(fmt.Sprintf("%s offers you no model %q.", client.Address(), names[0]),
			"Run `aigw models get` for the models you may use.", "If the model exists and you need it, ask your admin for access.")
	}

	var text strings.Builder

	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "MODEL\tNAME\tDESCRIPTION")

	for _, row := range rows {
		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\n", row.Name, row.DisplayName, row.Description)
	}

	_ = table.Flush()

	if emitErr := support.Emit(cmd, rows, strings.TrimSuffix(text.String(), "\n")); emitErr != nil {
		return emitErr
	}

	return nil
}

// list asks the rules about every model for a person without groups and
// for the groups the configuration names.
func list(ctx context.Context, settings *config.Config, policies *policy.Set, names []string) []listed {
	asked := survey.New(settings, policies, nil)

	var rows []listed

	for _, model := range settings.Models {
		if len(names) > 0 && !slices.Contains(names, model.Name) {
			continue
		}

		row := listed{Name: model.Name, Upstreams: []string{}, Access: explain.Access(ctx, settings, policies, model.Name, nil).Value}

		plan, planErr := asked.Plan(ctx, policy.User{}, model.Name)
		if planErr != nil {
			row.Upstreams = append(row.Upstreams, "the rules can't be evaluated")
		}

		if plan.Model != model.Name {
			row.Upstreams = append(row.Upstreams, "as "+plan.Model)
		}

		for _, step := range plan.Steps {
			row.Upstreams = append(row.Upstreams, step.Upstream)
		}

		rows = append(rows, row)
	}

	return rows
}

// configured lists the models of the configuration file for the shell's
// completion. Without a file, or after the one name a command takes, it
// offers nothing.
func configured(cmd *cobra.Command, opts *options, arguments []string) []string {
	if len(arguments) > 0 || !support.HasConfig(cmd) {
		return nil
	}

	settings, loadErr := opts.application.LoadConfig(cmd.Context(), support.ConfigPath(cmd))
	if loadErr != nil {
		return nil
	}

	names := make([]string, 0, len(settings.Models))
	for _, model := range settings.Models {
		names = append(names, model.Name)
	}

	return names
}
