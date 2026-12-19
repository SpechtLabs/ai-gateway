// Package support holds what the commands share: flags, output and errors.
package support

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"
)

// The process exit codes.
const (
	// ExitOK means the command succeeded.
	ExitOK = 0

	// ExitError means the command failed.
	ExitError = 1
)

// The output formats.
const (
	outputText = "text"
	outputJSON = "json"
)

const (
	flagConfig = "config"
	flagOutput = "output"

	envConfig = "AIGW_CONFIG"
)

// AddGlobalFlags adds the flags of every command.
func AddGlobalFlags(root *cobra.Command) {
	root.PersistentFlags().String(flagConfig, "", "configuration file, or gs://bucket/object#generation ("+envConfig+", or aigw.yaml)")
	root.PersistentFlags().StringP(flagOutput, "o", outputText, "output format: text or json")
}

// ConfigPath returns the chosen configuration file.
func ConfigPath(cmd *cobra.Command) string {
	return cmp.Or(cmd.Flag(flagConfig).Value.String(), os.Getenv(envConfig), "aigw.yaml")
}

// Emit prints value as JSON, or the text, depending on --output.
func Emit(cmd *cobra.Command, value any, text string) humane.Error {
	switch format := cmd.Flag(flagOutput).Value.String(); format {
	case outputJSON:
		encoder := json.NewEncoder(cmd.OutOrStdout())
		encoder.SetIndent("", "  ")
		encoder.SetEscapeHTML(false)

		if encodeErr := encoder.Encode(value); encodeErr != nil {
			return humane.Wrap(encodeErr, "The output could not be written.", "Check that stdout is open.")
		}

		return nil
	case outputText:
		if _, writeErr := fmt.Fprintln(cmd.OutOrStdout(), text); writeErr != nil {
			return humane.Wrap(writeErr, "The output could not be written.", "Check that stdout is open.")
		}

		return nil
	default:
		return humane.New(fmt.Sprintf("The output format %q is unknown.", format), "Use `--output text` or `--output json`.")
	}
}

// Structural completes a command that only groups others: it shows its help
// and refuses unknown verbs.
func Structural(cmd *cobra.Command) *cobra.Command {
	cmd.Args = cobra.NoArgs
	cmd.RunE = func(cmd *cobra.Command, _ []string) error { return cmd.Help() }

	return cmd
}

// DisplayError prints an error once, with its advice and its cause, and
// returns the exit code.
func DisplayError(writer io.Writer, err error) int {
	_, _ = fmt.Fprintf(writer, "Error: %s\n", err.Error())

	for current := err; current != nil; current = errors.Unwrap(current) {
		if current != err { //nolint:errorlint // Compares the position in the chain.
			_, _ = fmt.Fprintf(writer, "  because: %s\n", current.Error())
		}

		if problem, isHumane := current.(humane.Error); isHumane { //nolint:errorlint // Looks at one link at a time.
			for _, advice := range problem.Advice() {
				_, _ = fmt.Fprintf(writer, "  - %s\n", advice)
			}
		}
	}

	return ExitError
}
