// Package support holds what the commands share: flags, output, errors,
// help, and how a command finds the session and the gateway.
//
//	support.go  the global flags, the output and the display of errors
//	usage.go    errors about how a command was typed, with suggestions
//	help.go     the groups of the help and which flags it shows
//	session.go  the session of `aigw login` and who it belongs to
//	connect.go  the gateway and the files `aigw setup` writes
//	remote.go   the client for the admin API
//	browser.go  showing the address of a sign-in, with or without a browser
//	span.go     a flag for a length of time, with days
package support

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"
)

// The process exit codes.
const (
	// ExitOK means the command succeeded.
	ExitOK = 0

	// ExitError means the command failed.
	ExitError = 1

	// ExitUsage means the command was typed wrong: an unknown command or
	// flag, or a missing argument. Nothing was done.
	ExitUsage = 2
)

// The output formats.
const (
	outputText = "text"
	outputJSON = "json"
)

const (
	flagConfig = "config"
	flagOutput = "output"

	// annotationFormats holds, on a command's own --output flag, the formats
	// that command takes.
	annotationFormats = "aigw_output_formats"

	envConfig = "AIGW_CONFIG"

	defaultConfig = "aigw.yaml"
)

// AddGlobalFlags adds the flags of every command, and the check of the output
// format before a command runs.
func AddGlobalFlags(root *cobra.Command) {
	root.PersistentFlags().String(flagConfig, "", "configuration file, or gs://bucket/object#generation ("+envConfig+", or "+defaultConfig+")")
	root.PersistentFlags().StringP(flagOutput, "o", outputText, "output format: "+choice(outputText, outputJSON))
	root.PersistentPreRunE = checkOutput

	_ = root.RegisterFlagCompletionFunc(flagOutput, cobra.FixedCompletions([]string{outputText, outputJSON}, cobra.ShellCompDirectiveNoFileComp))
}

// AddOutputFormats gives one command more output formats than text and JSON.
// The command gets an --output flag of its own in place of the global one, so
// that its help names the formats it takes and every other command refuses
// them.
func AddOutputFormats(cmd *cobra.Command, formats ...string) {
	all := append([]string{outputText, outputJSON}, formats...)

	cmd.Flags().StringP(flagOutput, "o", outputText, "output format: "+choice(all...))
	cmd.Flag(flagOutput).Annotations = map[string][]string{annotationFormats: all}

	_ = cmd.RegisterFlagCompletionFunc(flagOutput, cobra.FixedCompletions(all, cobra.ShellCompDirectiveNoFileComp))
}

// checkOutput refuses an output format the command doesn't take, before the
// command does anything.
func checkOutput(cmd *cobra.Command, _ []string) error {
	flag := cmd.Flag(flagOutput)
	if flag == nil {
		return nil
	}

	formats := flag.Annotations[annotationFormats]
	if len(formats) == 0 {
		formats = []string{outputText, outputJSON}
	}

	if slices.Contains(formats, flag.Value.String()) {
		return nil
	}

	return unknownOutput(cmd, flag.Value.String(), formats)
}

// unknownOutput is the error for a format a command doesn't take.
func unknownOutput(cmd *cobra.Command, format string, formats []string) humane.Error {
	uses := make([]string, 0, len(formats))
	for _, known := range formats {
		uses = append(uses, "`--output "+known+"`")
	}

	return Usage(
		fmt.Sprintf("`%s` has no output format %q.", cmd.CommandPath(), format),
		"Use "+choice(uses...)+".",
	)
}

// choice joins words as "a, b or c".
func choice(words ...string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}

	return strings.Join(words[:len(words)-1], ", ") + " or " + words[len(words)-1]
}

// ConfigPath returns the chosen configuration file.
func ConfigPath(cmd *cobra.Command) string {
	return cmp.Or(cmd.Flag(flagConfig).Value.String(), os.Getenv(envConfig), defaultConfig)
}

// HasConfig reports whether there is a configuration file to read: one the
// person chose, or the default one in the working directory. Commands that
// can also ask a gateway do that when there is none.
func HasConfig(cmd *cobra.Command) bool {
	if cmp.Or(cmd.Flag(flagConfig).Value.String(), os.Getenv(envConfig)) != "" {
		return true
	}

	_, statErr := os.Stat(defaultConfig)

	return statErr == nil
}

// Output returns the chosen output format, for a command that has one more
// than text and JSON.
func Output(cmd *cobra.Command) string {
	return cmd.Flag(flagOutput).Value.String()
}

// IsText reports whether the output is for a person.
func IsText(cmd *cobra.Command) bool {
	return cmd.Flag(flagOutput).Value.String() == outputText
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
		return unknownOutput(cmd, format, []string{outputText, outputJSON})
	}
}

// Note prints a line for the person at the terminal, such as what a command
// is waiting for. It goes to stderr, so that stdout holds the result only.
func Note(cmd *cobra.Command, text string) {
	_, _ = fmt.Fprintln(cmd.ErrOrStderr(), text)
}

// Structural completes a command that only groups others: it shows its help
// and refuses unknown verbs.
func Structural(cmd *cobra.Command) *cobra.Command {
	cmd.Args = unknownCommand
	cmd.RunE = func(cmd *cobra.Command, _ []string) error { return cmd.Help() }

	return cmd
}

// DisplayError prints an error once, with its advice and its cause, and
// returns the exit code. failed is the command that returned it.
func DisplayError(writer io.Writer, failed *cobra.Command, err error) int {
	if _, isHumane := err.(humane.Error); !isHumane { //nolint:errorlint // Only the outermost error decides.
		// What cobra says about flags and arguments is no sentence.
		err = Usage(sentence(err.Error()), "Run `"+failed.CommandPath()+" --help` for the flags and an example.")
	}

	_, _ = fmt.Fprintf(writer, "Error: %s\n", err.Error())

	shown := err.Error()

	for current := err; current != nil; current = errors.Unwrap(current) {
		// Wrapped errors often repeat the end of the one around them.
		if text := current.Error(); current != err && !strings.Contains(shown, text) { //nolint:errorlint // Compares the position in the chain.
			_, _ = fmt.Fprintf(writer, "  because: %s\n", text)

			shown = text
		}

		if problem, isHumane := current.(humane.Error); isHumane { //nolint:errorlint // Looks at one link at a time.
			for _, advice := range problem.Advice() {
				_, _ = fmt.Fprintf(writer, "  - %s\n", advice)
			}
		}
	}

	if IsUsage(err) {
		return ExitUsage
	}

	return ExitError
}

// sentence makes a message of a library a sentence.
func sentence(text string) string {
	if text == "" {
		return "The command failed."
	}

	text = strings.ToUpper(text[:1]) + text[1:]
	if !strings.HasSuffix(text, ".") {
		text += "."
	}

	return text
}
