package models

import (
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/config/explain"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/routing/route"
)

// listed is a row of the list.
type listed struct {
	Name      string   `json:"name"`
	Upstreams []string `json:"upstreams"`
	Access    string   `json:"access"`
}

func newGetCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:     "get [model]",
		Aliases: []string{"list", "ls"},
		Short:   "List the models, where they run and who may use them",
		Args:    cobra.MaximumNArgs(1),
		RunE:    func(cmd *cobra.Command, args []string) error { return runGet(cmd, opts, args) },
	}
}

func runGet(cmd *cobra.Command, opts *options, names []string) error {
	settings, loadErr := opts.application.LoadConfig(cmd.Context(), support.ConfigPath(cmd))
	if loadErr != nil {
		return loadErr
	}

	rows := list(settings, names)
	if len(rows) == 0 {
		return humane.New("There is no such model.", "Run `aigw models get` without a name.")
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

func list(settings *config.Config, names []string) []listed {
	routes := route.New(settings.Routes, settings.Upstreams)

	var rows []listed

	for _, model := range settings.Models {
		if len(names) > 0 && !slices.Contains(names, model.Name) {
			continue
		}

		row := listed{Name: model.Name, Upstreams: []string{}, Access: explain.Access(settings, model.Name).Value}
		for _, target := range routes.Candidates(identity.Principal{}, model.Name) {
			row.Upstreams = append(row.Upstreams, target.Upstream)
		}

		rows = append(rows, row)
	}

	return rows
}
