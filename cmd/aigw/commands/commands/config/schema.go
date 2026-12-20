package config

import (
	"encoding/json"
	"fmt"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/config/schema"
)

func newSchemaCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "schema",
		Short: "Print the JSON Schema of the configuration for editors",
		Long: "Print a JSON Schema of the configuration file. Every key has its description,\n" +
			"its default if it has one, and its allowed values if they are fixed, all taken\n" +
			"from the code of this version.\n\n" +
			"An editor with the YAML language server completes keys, shows the descriptions\n" +
			"and marks mistakes once the first line of the file names the schema:\n\n" +
			"  # yaml-language-server: $schema=./aigw.schema.json",
		Example: "  aigw config schema > aigw.schema.json",
		Args:    support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			content, encodeErr := json.MarshalIndent(schema.New(), "", "  ")
			if encodeErr != nil {
				return humane.Wrap(encodeErr, "The schema can't be written.", "Report this as a bug.")
			}

			if _, writeErr := fmt.Fprintln(cmd.OutOrStdout(), string(content)); writeErr != nil {
				return humane.Wrap(writeErr, "The output could not be written.", "Check that stdout is open.")
			}

			return nil
		},
	}
}
